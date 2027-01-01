package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/signin"
)

const (
	// AgentResumeMargin is added to the reset time for clock skew between this
	// server and Anthropic.
	AgentResumeMargin = 3 * time.Minute

	// SignInRetryInterval is how long after a sign-in failure the resumer
	// tries again. A failed sign-in answers within moments and costs no tokens,
	// so a short interval is cheap.
	SignInRetryInterval = 15 * time.Minute
	// SignInGiveUp is how long after the first sign-in failure the retries
	// go on before the resumer gives up.
	SignInGiveUp = 24 * time.Hour

	settingAgentAutoResume        = "agent_auto_resume"
	settingAgentAutoResumeDefault = "agent_auto_resume_default"

	// autoResumeOnSQL is the effective auto resume setting as a SQL condition:
	// the stored value, else the config default, else on. Task queries embed it
	// so no reader of tasks can show a resume time while the setting is off.
	autoResumeOnSQL = `COALESCE((SELECT value FROM settings WHERE key = 'agent_auto_resume'),
			(SELECT value FROM settings WHERE key = 'agent_auto_resume_default'), 'true') = 'true'`
)

// limitResetRE matches the text claude prints when the usage limit is hit,
// for example "Claude usage limit reached|resets at 3pm (Asia/Tokyo)".
var limitResetRE = regexp.MustCompile(`resets at (\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*\(([^)]+)\)`)

// parseLimitReset returns the first wall time strictly after at that the
// usage limit text names, in the zone the text names. The zone's offset on the
// reset date is used, so a daylight saving change in between is honored.
func parseLimitReset(text string, at time.Time) (time.Time, bool) {
	m := limitResetRE.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	loc, err := time.LoadLocation(m[4])
	if err != nil {
		return time.Time{}, false
	}
	hour, _ := strconv.Atoi(m[1])
	minute := 0
	if m[2] != "" {
		minute, _ = strconv.Atoi(m[2])
	}
	switch m[3] {
	case "am", "pm":
		if hour < 1 || hour > 12 {
			return time.Time{}, false
		}
		hour %= 12
		if m[3] == "pm" {
			hour += 12
		}
	}
	if hour > 23 || minute > 59 {
		return time.Time{}, false
	}
	local := at.In(loc)
	t := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if !t.After(at) {
		t = time.Date(local.Year(), local.Month(), local.Day()+1, hour, minute, 0, 0, loc)
	}
	return t, true
}

// resumeFromRejected reads the reset time of a rejected rate_limit_event. The
// top level resetsAt belongs to the window that rejected. A missing or past
// time gives now plus the margin.
func resumeFromRejected(info json.RawMessage, now time.Time) time.Time {
	var p struct {
		ResetsAt float64 `json:"resetsAt"` // may be fractional
	}
	_ = json.Unmarshal(info, &p)
	whole := int64(p.ResetsAt)
	t := time.Unix(whole, int64((p.ResetsAt-float64(whole))*1e9)).UTC().Add(AgentResumeMargin)
	if p.ResetsAt <= 0 || t.Before(now.Add(AgentResumeMargin)) {
		return now.Add(AgentResumeMargin)
	}
	return t
}

// resumeFromResult reads the usage limit text of an error result. ok is false
// when the result is not a usage limit error or names no parsable time.
func resumeFromResult(payload json.RawMessage, at time.Time) (time.Time, bool) {
	var p struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
	}
	if json.Unmarshal(payload, &p) != nil || !p.IsError || !strings.Contains(p.Result, "usage limit") {
		return time.Time{}, false
	}
	t, ok := parseLimitReset(p.Result, at)
	if !ok {
		return time.Time{}, false
	}
	return t.Add(AgentResumeMargin), true
}

// signInFailed reports whether an error result says the backend is not signed
// in (an expired claude login, a Codex 401).
func signInFailed(payload json.RawMessage) bool {
	var p struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
	}
	return json.Unmarshal(payload, &p) == nil && p.IsError && signin.Failure(p.Result)
}

// resultSucceeded reports whether a result event ended its turn without an
// error, meaning the turn did not stop on the limit.
func resultSucceeded(payload json.RawMessage) bool {
	var p struct {
		IsError bool   `json:"is_error"`
		Subtype string `json:"subtype"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return false
	}
	return !p.IsError && (p.Subtype == "" || p.Subtype == "success")
}

// SetAgentAutoResumeDefault sets the config value that applies while no
// setting is stored. Call it once at startup.
//
// The default is kept in the settings table, not in memory, so that the SQL of
// every task read (autoResumeOnSQL) can apply it in one place. The table is
// per database, which keeps the default per Store.
func (s *Store) SetAgentAutoResumeDefault(v bool) error {
	return s.withTx(context.Background(), func(tx *sql.Tx) error {
		return setSettingTx(tx, "config", settingAgentAutoResumeDefault, strconv.FormatBool(v))
	})
}

func (s *Store) autoResumeTx(tx *sql.Tx) (stored *bool, effective bool, err error) {
	effective = true
	if d, ok, err := getSettingTx(tx, settingAgentAutoResumeDefault); err != nil {
		return nil, false, err
	} else if ok {
		effective = d == "true"
	}
	v, ok, err := getSettingTx(tx, settingAgentAutoResume)
	if err != nil || !ok {
		return nil, effective, err
	}
	b := v == "true"
	return &b, b, nil
}

// AgentAutoResume returns the stored setting (nil when none) and the effective
// value: the stored one, else the config default.
func (s *Store) AgentAutoResume(ctx context.Context) (stored *bool, effective bool, err error) {
	err = s.readTx(ctx, func(tx *sql.Tx) (err error) {
		stored, effective, err = s.autoResumeTx(tx)
		return err
	})
	return stored, effective, err
}

// SetAgentAutoResume stores the setting. Pending resumes stay stored while it
// is off.
func (s *Store) SetAgentAutoResume(ctx context.Context, actor string, v bool) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		return setSettingTx(tx, actor, settingAgentAutoResume, strconv.FormatBool(v))
	})
}

// hideResumeIfOff drops the resume time from sessions that are about to leave
// the store while auto resume is off.
func (s *Store) hideResumeIfOff(tx *sql.Tx, sessions ...*model.AgentSession) error {
	_, on, err := s.autoResumeTx(tx)
	if err != nil || on {
		return err
	}
	for _, a := range sessions {
		a.ResumeAt = nil
	}
	return nil
}

// evTime is the time an event happened: its own created_at, else fallback.
func evTime(ev model.AgentEvent, fallback time.Time) time.Time {
	if ev.CreatedAt.IsZero() {
		return fallback
	}
	return ev.CreatedAt
}

// DueAgentResumes returns the sessions whose resume time is at or before now,
// in the order of the Priority view. It is empty while auto resume is off.
func (s *Store) DueAgentResumes(ctx context.Context, now time.Time) ([]model.AgentResumeCandidate, error) {
	out := []model.AgentResumeCandidate{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		_, on, err := s.autoResumeTx(tx)
		if err != nil || !on {
			return err
		}
		rows, err := tx.Query(`SELECT a.id, p.prefix, t.number, a.resume_at, a.resume_kind,
				`+restartSQL+`
			FROM agent_sessions a
			JOIN tasks t ON t.id = a.task_id
			JOIN projects p ON p.id = t.project_id
			WHERE a.resume_at <> '' AND a.resume_at <= ?
			ORDER BY `+priorityViewOrder+`, a.created_at, a.id`, formatTime(now))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c model.AgentResumeCandidate
			var at string
			if err := rows.Scan(&c.SessionID, &c.Task.Prefix, &c.Task.Number, &at, &c.Kind, &c.Restart); err != nil {
				return err
			}
			if c.Kind == "" {
				c.Kind = model.ResumeKindUsageLimit
			}
			// Only a sign-in retry restarts; a usage limit needs a conversation.
			c.Restart = c.Restart && c.Kind == model.ResumeKindSignIn
			if c.ResumeAt, err = parseTime(at); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// ResumeOutcome is what TakeAgentResume decided for a session.
type ResumeOutcome int

const (
	// ResumeSend: the resume was claimed, the caller sends the message.
	ResumeSend ResumeOutcome = iota
	// ResumeGone: nothing to do. No resume is pending, it is not due yet, or it
	// was due but the state no longer allows it and the resume was cleared.
	ResumeGone
	// ResumeExhausted: the resume was cleared because the count reached the
	// maximum.
	ResumeExhausted
	// ResumeExpired: a sign-in retry was cleared because the sign-in kept
	// failing for SignInGiveUp.
	ResumeExpired
	// ResumeFull: the session's runner has no free slot. The resume stays
	// pending.
	ResumeFull
)

// restartSQL says that a session a failed to sign in before it had a
// conversation, so that its resume is a new session.
const restartSQL = `(a.state = 'failed' AND NOT EXISTS (SELECT 1 FROM agent_events e WHERE e.session_id = a.id AND e.source = 'claude' AND e.type = 'system/init'))`

// TakeAgentResume claims a due resume in one transaction, so a second caller
// finds nothing left. On ResumeSend the resume time is cleared and the count
// incremented before the caller sends the message. The caller announces the
// resume with AnnounceAgentResumed once the message was delivered.
func (s *Store) TakeAgentResume(ctx context.Context, sessionID string, now time.Time, maxCount int) (ResumeOutcome, error) {
	out := ResumeGone
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var at, state, kind, since, runnerID string
		var restart bool
		var taskID sql.NullString
		var count int
		err := tx.QueryRow(`SELECT resume_at, state, resume_count, task_id, resume_kind, sign_in_since, runner_id, `+restartSQL+` FROM agent_sessions a WHERE id = ?`, sessionID).
			Scan(&at, &state, &count, &taskID, &kind, &since, &runnerID, &restart)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if at == "" || at > formatTime(now) {
			return nil
		}
		clearResume := func() error {
			_, err := tx.Exec(`UPDATE agent_sessions SET resume_at = '' WHERE id = ?`, sessionID)
			return err
		}
		// A chat is never resumed automatically (DueAgentResumes joins tasks), so
		// a stray resume time on one is dropped.
		if !taskID.Valid {
			return clearResume()
		}
		// full keeps the resume for a later try. A restart is a new session, whose
		// runner CreateAgentSession checks.
		full := func() (bool, error) {
			if restart && kind == model.ResumeKindSignIn {
				return false, nil
			}
			err := checkRunnerSlotTx(tx, runnerID)
			if errors.Is(err, ErrRunnerFull) {
				out = ResumeFull
				return true, nil
			}
			return false, err
		}
		// An older stopped or failed session must not come back to life next
		// to the session the owner started after it.
		var newest string
		if err := tx.QueryRow(`SELECT id FROM agent_sessions WHERE task_id = ? AND state <> 'finished'
			ORDER BY created_at DESC, id DESC LIMIT 1`, taskID.String).Scan(&newest); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch {
		case newest != sessionID:
			return clearResume()
		case state != string(model.AgentIdle) && state != string(model.AgentStopped) && state != string(model.AgentFailed):
			return clearResume()
		case kind == model.ResumeKindSignIn:
			// Sign-in retries are bounded by time, not by count: each one
			// ends at once while the sign-in is still missing.
			if t, err := parseTime(since); err == nil && now.Sub(t) > SignInGiveUp {
				out = ResumeExpired
				_, err := tx.Exec(`UPDATE agent_sessions SET resume_at = '', sign_in_since = '' WHERE id = ?`, sessionID)
				return err
			}
			if wait, err := full(); wait || err != nil {
				return err
			}
			out = ResumeSend
			_, err := tx.Exec(`UPDATE agent_sessions SET resume_at = '' WHERE id = ?`, sessionID)
			return err
		case count >= maxCount:
			out = ResumeExhausted
			// The owner is told by the caller. Starting over keeps a later limit
			// hit after the owner's own message from stopping at once.
			_, err := tx.Exec(`UPDATE agent_sessions SET resume_at = '', resume_count = 0 WHERE id = ?`, sessionID)
			return err
		}
		if wait, err := full(); wait || err != nil {
			return err
		}
		out = ResumeSend
		_, err = tx.Exec(`UPDATE agent_sessions SET resume_at = '', resume_count = resume_count + 1 WHERE id = ?`, sessionID)
		return err
	})
	return out, err
}

// RestoreAgentResume puts back a resume that TakeAgentResume claimed but whose
// message could not be sent because the server was shutting down.
//
// It only restores a claim nobody touched since: the resume time is still
// empty, the count is still at least the one Take added (ClearAgentResume and
// CreateAgentSession reset it to 0), and the session is not running again
// (an owner message moves it there without touching the count). Otherwise the
// owner cancelled the resume while the message was in flight.
//
// A sign-in retry does not touch the count, so the owner's cancel is told by
// sign_in_since instead, which ClearAgentResume empties.
func (s *Store) RestoreAgentResume(ctx context.Context, sessionID string, at time.Time, kind string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if kind == model.ResumeKindSignIn {
			_, err := tx.Exec(`UPDATE agent_sessions SET resume_at = ?, resume_kind = ?
				WHERE id = ? AND resume_at = '' AND sign_in_since <> ''
				AND state IN ('idle', 'stopped', 'failed')`, formatTime(at), kind, sessionID)
			return err
		}
		_, err := tx.Exec(`UPDATE agent_sessions SET resume_at = ?, resume_count = resume_count - 1
			WHERE id = ? AND resume_at = '' AND resume_count >= 1
			AND state IN ('idle', 'stopped', 'failed')`, formatTime(at), sessionID)
		return err
	})
}

// AnnounceAgentResumed tells the owner that the resumer's message reached the
// session. It is not sent by TakeAgentResume, since the message may fail.
func (s *Store) AnnounceAgentResumed(ctx context.Context, sessionID string) error {
	var due *model.AgentAttention
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		items, err := queryAttention(tx, `AND a.id = ?`, sessionID)
		if err != nil {
			return err
		}
		// A finished session is absent: nothing to tell the owner.
		if len(items) == 1 {
			items[0].Resumed = true
			items[0].ResumeAt = nil
			due = &items[0]
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.notifyAgent(due)
	return nil
}

// ClearAgentResume cancels a pending resume and resets the count, as when the
// owner takes the session over.
func (s *Store) ClearAgentResume(ctx context.Context, sessionID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE agent_sessions SET resume_at = '', resume_count = 0, sign_in_since = '' WHERE id = ?`, sessionID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}
