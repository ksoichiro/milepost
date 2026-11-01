package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

const (
	// AgentResumeMargin is added to the reset time for clock skew between this
	// server and Anthropic.
	AgentResumeMargin = 3 * time.Minute

	settingAgentAutoResume = "agent_auto_resume"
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
func (s *Store) SetAgentAutoResumeDefault(v bool) { s.autoResumeOff.Store(!v) }

func (s *Store) autoResumeTx(tx *sql.Tx) (stored *bool, effective bool, err error) {
	effective = !s.autoResumeOff.Load()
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
