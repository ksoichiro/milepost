package store

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/signin"
)

const (
	agentSessionCols = `id, task_id, conversation_id, worktree_path, branch, base_commit, model, effort,
		permission_mode, state, state_detail, host_pid, host_seen_at, actor, start_trigger, created_at, updated_at, finished_at, resume_at, resume_kind, attention,
		project_id, kind, title, subject_task_id, done_at <> '', backend, runner_id, runner_repo_path, host_missed`
	// liveStates are the states in which a task may not get another session.
	liveStates = `('starting', 'running', 'requires_action', 'idle')`

	hostExitDefaultDetail = "The agent process ended unexpectedly"
)

func scanAgentSession(r rowScanner) (*model.AgentSession, error) {
	var a model.AgentSession
	var state, kind string
	var seen, finished sql.NullString
	var resume string
	var created, updated string
	var project sql.NullString
	if err := r.Scan(&a.ID, &a.TaskID, &a.ConversationID, &a.WorktreePath, &a.Branch, &a.BaseCommit,
		&a.Model, &a.Effort, &a.PermissionMode, &state, &a.StateDetail, &a.HostPID, &seen, &a.Actor,
		&a.Trigger, &created, &updated, &finished, &resume, &a.ResumeKind, &a.Attention, &project, &kind, &a.Title, &a.SubjectTaskID, &a.Done, &a.Backend, &a.RunnerID, &a.RunnerRepoPath, &a.HostMissed); err != nil {
		return nil, err
	}
	a.State = model.AgentState(state)
	a.Kind = model.AgentKind(kind)
	a.ProjectID = project.String
	a.Help = !project.Valid && a.Kind == model.AgentKindChat
	var err error
	if a.CreatedAt, a.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	if seen.Valid {
		t, err := parseTime(seen.String)
		if err != nil {
			return nil, err
		}
		a.HostSeenAt = &t
	}
	if finished.Valid {
		t, err := parseTime(finished.String)
		if err != nil {
			return nil, err
		}
		a.FinishedAt = &t
	}
	if resume != "" {
		t, err := parseTime(resume)
		if err != nil {
			return nil, err
		}
		a.ResumeAt = &t
		if a.ResumeKind == "" {
			a.ResumeKind = model.ResumeKindUsageLimit
		}
	} else {
		a.ResumeKind = ""
	}
	return &a, nil
}

func sessionPtrs(as []model.AgentSession) []*model.AgentSession {
	out := make([]*model.AgentSession, len(as))
	for i := range as {
		out[i] = &as[i]
	}
	return out
}

func queryAgentSessions(tx *sql.Tx, where string, args ...any) ([]model.AgentSession, error) {
	rows, err := tx.Query(`SELECT `+agentSessionCols+` FROM agent_sessions `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.AgentSession{}
	for rows.Next() {
		a, err := scanAgentSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// loadAgentSessions returns a task's sessions, newest first, without events.
// The resume time is hidden while auto resume is off, here so that every
// reader of a task's sessions gets the same answer.
func (s *Store) loadAgentSessions(tx *sql.Tx, taskID string) ([]model.AgentSession, error) {
	out, err := queryAgentSessions(tx, `WHERE task_id = ? ORDER BY created_at DESC, id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	return out, s.hideResumeIfOff(tx, sessionPtrs(out)...)
}

func agentSessionByID(tx *sql.Tx, id string) (*model.AgentSession, error) {
	a, err := scanAgentSession(tx.QueryRow(`SELECT `+agentSessionCols+` FROM agent_sessions WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "agent session "+id)
	}
	return a, nil
}

// CreateAgentSession adds a session in the starting state. A task has at most
// one session that is starting, running, waiting for the owner or idle.
func (s *Store) CreateAgentSession(ctx context.Context, actor string, id model.DisplayID, in model.NewAgentSession) (*model.AgentSession, error) {
	var out *model.AgentSession
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var live int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM agent_sessions WHERE task_id = ? AND state IN `+liveStates, t.ID).Scan(&live); err != nil {
			return err
		}
		if live > 0 {
			return fmt.Errorf("%w: task %s already has a live agent session", ErrConflict, id)
		}
		runnerID := model.LocalRunnerID
		if in.WaitsForRunner {
			runnerID = ""
		}
		if in.WithinRunnerLimit {
			if err := checkRunnerSlotTx(tx, cmp.Or(runnerID, in.PlannedRunnerID)); err != nil {
				return err
			}
		}
		// The owner moved on to a new session, so an older one must not be
		// resumed next to it.
		if _, err := tx.Exec(`UPDATE agent_sessions SET resume_at = '', resume_count = 0, sign_in_since = '' WHERE task_id = ?`, t.ID); err != nil {
			return err
		}
		trigger := in.Trigger
		if trigger == "" {
			trigger = model.AgentTriggerManual
		}
		sid := ulid.Make().String()
		now := nowString()
		if _, err := tx.Exec(
			`INSERT INTO agent_sessions (id, task_id, project_id, conversation_id, worktree_path, branch, base_commit, model, effort,
			   permission_mode, state, actor, prompt, start_trigger, created_at, updated_at, backend, prompt_images, runner_id, chosen_runner_id, planned_runner_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sid, t.ID, t.ProjectID, in.ConversationID, in.WorktreePath, in.Branch, in.BaseCommit, in.Model, in.Effort,
			in.PermissionMode, string(model.AgentStarting), actor, in.Prompt, trigger, now, now, backendOrClaude(in.Backend),
			strings.Join(in.PromptImages, ","), runnerID, in.ChosenRunnerID, in.PlannedRunnerID); err != nil {
			return fmt.Errorf("insert agent session: %w", err)
		}
		// The scheduler's start gets its own field so the activity can say so.
		field := "agent_session"
		if trigger == model.AgentTriggerSchedule {
			field = "agent_auto_start"
		}
		if err := appendActivity(tx, t.ID, actor, field, nil, &sid); err != nil {
			return err
		}
		if err := appendEvent(tx, actor, "agent_session.started", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "session_id": sid, "trigger": trigger}); err != nil {
			return err
		}
		out, err = agentSessionByID(tx, sid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetAgentSession returns one session.
func (s *Store) GetAgentSession(ctx context.Context, sessionID string) (*model.AgentSession, error) {
	var out *model.AgentSession
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		if out, err = agentSessionByID(tx, sessionID); err != nil {
			return err
		}
		return s.hideResumeIfOff(tx, out)
	})
	return out, err
}

// AgentHostInfo returns what a host needs to start claude. A session with
// stored claude events has a conversation to resume, so it gets no prompt;
// host events alone (a host that failed before claude printed anything) do
// not count. LastSeq includes rate limit events that are stored on the session
// only, so the host does not reuse their seq. A chat's worktree is its
// project's repo_path; its instructions are the caller's to fill in.
func (s *Store) AgentHostInfo(ctx context.Context, sessionID string) (*model.AgentHostInfo, error) {
	var out model.AgentHostInfo
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		a, err := agentSessionByID(tx, sessionID)
		if err != nil {
			return err
		}
		var prompt, promptImages string
		var hasClaude bool
		if err := tx.QueryRow(
			`SELECT prompt, prompt_images, EXISTS (SELECT 1 FROM agent_events WHERE session_id = s.id AND source = 'claude'),
			   MAX((SELECT COALESCE(MAX(seq), 0) FROM agent_events WHERE session_id = s.id), s.rate_limit_seq)
			 FROM agent_sessions s WHERE id = ?`, sessionID).Scan(&prompt, &promptImages, &hasClaude, &out.LastSeq); err != nil {
			return err
		}
		out.Worktree, out.ConversationID, out.Kind, out.Backend, out.Help = a.WorktreePath, a.ConversationID, a.Kind, a.Backend, a.Help
		if a.Help {
			// A help chat has no repository: the manager gives it an empty
			// directory of its own.
			out.Worktree = ""
		} else if a.Kind == model.AgentKindChat {
			// A chat runs in the project's repository, read now rather than
			// stored, so a moved repository is followed on the next resume.
			out.Worktree = a.RunnerRepoPath
			if a.RunnerID == model.LocalRunnerID {
				var repo sql.NullString
				if err := tx.QueryRow(`SELECT repo_path FROM projects WHERE id = ?`, a.ProjectID).Scan(&repo); err != nil {
					return err
				}
				out.Worktree = repo.String
			}
		}
		out.Model, out.Effort, out.PermissionMode = a.Model, a.Effort, a.PermissionMode
		// A Codex session whose thread ID never arrived has nothing to resume:
		// it starts over with its prompt instead of losing the history later.
		out.Resume = hasClaude && (a.Backend != model.AgentBackendCodex || a.ConversationID != "")
		if !out.Resume {
			out.Prompt = prompt
			if promptImages != "" {
				out.PromptImages = strings.Split(promptImages, ",")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ClaimAgentHost stores token as the session's current host token, replacing
// the one of any earlier host.
func (s *Store) ClaimAgentHost(ctx context.Context, sessionID, token string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE agent_sessions SET host_token = ? WHERE id = ?`, token, sessionID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: agent session %s", ErrNotFound, sessionID)
		}
		return nil
	})
}

// AgentHostToken returns the token of the session's current host, empty when
// no host has claimed the session.
func (s *Store) AgentHostToken(ctx context.Context, sessionID string) (string, error) {
	var token string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return notFoundIfNoRows(tx.QueryRow(`SELECT host_token FROM agent_sessions WHERE id = ?`, sessionID).Scan(&token), "agent session "+sessionID)
	})
	return token, err
}

// SetAgentSpoolSeq keeps the largest event number in the spool of a session's
// host, which the host reports because the file may be on another machine.
func (s *Store) SetAgentSpoolSeq(ctx context.Context, sessionID string, seq int64) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agent_sessions SET spool_seq = MAX(spool_seq, ?) WHERE id = ?`, seq, sessionID)
		return err
	})
}

// ListAgentSessions returns a task's sessions, newest first.
func (s *Store) ListAgentSessions(ctx context.Context, taskID string) ([]model.AgentSession, error) {
	var out []model.AgentSession
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.loadAgentSessions(tx, taskID)
		return err
	})
	return out, err
}

// LiveAgentSessions returns the sessions in starting, running,
// requires_action or idle, oldest first.
func (s *Store) LiveAgentSessions(ctx context.Context) ([]model.AgentSession, error) {
	var out []model.AgentSession
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		if out, err = queryAgentSessions(tx, `WHERE state IN `+liveStates+` ORDER BY created_at, id`); err != nil {
			return err
		}
		return s.hideResumeIfOff(tx, sessionPtrs(out)...)
	})
	return out, err
}

// StoppedWorktreeSessions returns the task sessions in stopped or failed that
// still have a worktree path, oldest first. A finished session is left out:
// its worktree is already removed or kept on purpose.
func (s *Store) StoppedWorktreeSessions(ctx context.Context) ([]model.AgentSession, error) {
	var out []model.AgentSession
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		if out, err = queryAgentSessions(tx, `WHERE kind = 'task' AND state IN ('stopped', 'failed') AND worktree_path <> '' ORDER BY updated_at, id`); err != nil {
			return err
		}
		return s.hideResumeIfOff(tx, sessionPtrs(out)...)
	})
	return out, err
}

// AgentAttention returns the newest session that is not finished of every
// task, the one the list badge describes, ordered by task, followed by every
// chat that is not finished, a chat the owner marked done only while it works
// or waits. Question is true
// when such a session waits for the owner and its newest permission request
// is an AskUserQuestion.
func (s *Store) AgentAttention(ctx context.Context) ([]model.AgentAttention, error) {
	var out []model.AgentAttention
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		if out, err = queryAttention(tx, ""); err != nil {
			return err
		}
		// A stopped chat stays listed (as your_turn) until the owner marks it
		// done, so an answer that arrived is not forgotten once idle_timeout
		// stopped the host. Migration 65 marked the chats that were already
		// stopped done, so they do not all show up at once.
		chats, err := queryChatAttention(tx, "")
		if err != nil {
			return err
		}
		out = append(out, chats...)
		_, on, err := s.autoResumeTx(tx)
		if err != nil || on {
			return err
		}
		for i := range out {
			out[i].ResumeAt = nil
		}
		return nil
	})
	if out == nil {
		out = []model.AgentAttention{}
	}
	return out, err
}

// queryAttention runs the task half of the AgentAttention query; where is
// appended to its WHERE clause and must start with AND.
func queryAttention(tx *sql.Tx, where string, args ...any) ([]model.AgentAttention, error) {
	return scanAttention(tx, model.AgentKindTask, `SELECT a.id, p.prefix, t.number, t.title, `+attentionCols+`
		FROM agent_sessions a
		JOIN tasks t ON t.id = a.task_id
		JOIN projects p ON p.id = t.project_id
		WHERE a.id = (SELECT b.id FROM agent_sessions b
			WHERE b.task_id = a.task_id AND b.state <> 'finished'
			ORDER BY b.created_at DESC, b.id DESC LIMIT 1) `+where+`
		ORDER BY p.prefix, t.number`, args...)
}

// queryChatAttention is queryAttention for chats. A chat has no task to be
// the newest session of, so every chat that is not finished is its own item.
// A help chat has no project, so its prefix is empty. A done chat that only
// waits (idle or stopped) has been read and is left out.
func queryChatAttention(tx *sql.Tx, where string, args ...any) ([]model.AgentAttention, error) {
	return scanAttention(tx, model.AgentKindChat, `SELECT a.id, COALESCE(p.prefix, ''), 0, a.title, `+attentionCols+`
		FROM agent_sessions a
		LEFT JOIN projects p ON p.id = a.project_id
		WHERE a.kind = 'chat' AND a.state <> 'finished'
		  AND NOT (a.done_at <> '' AND a.state IN ('idle', 'stopped')) `+where+`
		ORDER BY COALESCE(p.prefix, ''), a.created_at, a.id`, args...)
}

// attentionCols is what both attention queries select after the session id,
// project prefix, task number and title.
const attentionCols = agentBadge + `,
			a.resume_at, a.resume_kind,
			a.state = 'requires_action' AND COALESCE((SELECT
				json_extract(e.payload, '$.request.tool_name') = 'AskUserQuestion'
				FROM agent_events e WHERE e.session_id = a.id AND e.source = 'claude'
				  AND e.type = 'control_request/can_use_tool'
				ORDER BY e.seq DESC LIMIT 1), 0), a.attention, a.created_at`

func scanAttention(tx *sql.Tx, kind model.AgentKind, query string, args ...any) ([]model.AgentAttention, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.AgentAttention{}
	for rows.Next() {
		var a model.AgentAttention
		var number int64
		var resume, started string
		if err := rows.Scan(&a.SessionID, &a.ProjectPrefix, &number, &a.Title, &a.Badge, &resume, &a.ResumeKind, &a.Question, &a.Reason, &started); err != nil {
			return nil, err
		}
		var err error
		if a.StartedAt, err = parseTime(started); err != nil {
			return nil, err
		}
		if resume != "" {
			t, err := parseTime(resume)
			if err != nil {
				return nil, err
			}
			a.ResumeAt = &t
			if a.ResumeKind == "" {
				a.ResumeKind = model.ResumeKindUsageLimit
			}
		} else {
			a.ResumeKind = ""
		}
		a.Kind = string(kind)
		if kind == model.AgentKindTask {
			a.DisplayID = model.DisplayID{Prefix: a.ProjectPrefix, Number: number}.String()
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// attentionOf returns the attention item of a task's newest session that is
// not finished, or nil when the task has none.
func (s *Store) attentionOf(tx *sql.Tx, taskID *string) (*model.AgentAttention, error) {
	if taskID == nil {
		return nil, nil
	}
	items, err := queryAttention(tx, `AND a.task_id = ?`, *taskID)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return s.hideResumeIfOffOf(tx, &items[0])
}

// attentionOfSession returns the attention item a write to session a may
// notify about: the task's newest live session for a task session, the chat
// itself for a chat. It is nil when there is none (a finished chat).
func (s *Store) attentionOfSession(tx *sql.Tx, a *model.AgentSession) (*model.AgentAttention, error) {
	if a.TaskID != nil {
		return s.attentionOf(tx, a.TaskID)
	}
	items, err := queryChatAttention(tx, `AND a.id = ?`, a.ID)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return s.hideResumeIfOffOf(tx, &items[0])
}

// hideResumeIfOffOf hides the resume time like the public AgentAttention, so
// a push with auto resume off reads as a plain "Your turn".
func (s *Store) hideResumeIfOffOf(tx *sql.Tx, item *model.AgentAttention) (*model.AgentAttention, error) {
	if _, on, err := s.autoResumeTx(tx); err != nil {
		return nil, err
	} else if !on {
		item.ResumeAt = nil
	}
	return item, nil
}

// pushDue reports whether a write that moved a task's attention from before
// to after should notify the owner: the badge is one that needs them and it
// differs from the previous one (or the session is a different one). Moving
// to a state with the same badge, such as idle to stopped, stays quiet.
func pushDue(before, after *model.AgentAttention) bool {
	if after == nil {
		return false
	}
	switch after.Badge {
	case "needs_you", "your_turn", "failed":
	default:
		return false
	}
	// A reply to read is news for a chat, but a limit result is not: a chat
	// has no auto resume to announce.
	if after.Kind == "chat" && after.Badge == "your_turn" && after.ResumeAt != nil {
		return false
	}
	if before == nil || before.SessionID != after.SessionID || before.Badge != after.Badge {
		return true
	}
	// The limit result arrives before its reset time is known, so the same
	// your_turn gains (or changes) a resume time and is news again. Other
	// badges already notified and a resume time adds nothing for them.
	return after.Badge == "your_turn" && after.ResumeAt != nil && (before.ResumeAt == nil || !before.ResumeAt.Equal(*after.ResumeAt))
}

// NotifyAgent sends an event that is not a session badge change, such as the end
// of a background job. Callers invoke it outside any transaction.
func (s *Store) NotifyAgent(a model.AgentAttention) { s.notifyAgent(&a) }

// notifyAgent calls the notifier. It is called after withTx returned, so the
// transaction is committed and writeMu is released.
func (s *Store) notifyAgent(a *model.AgentAttention) {
	if a != nil && s.notifier != nil {
		s.notifier(*a)
	}
}

// UpdateAgentSession changes the fields that are set in u.
func (s *Store) UpdateAgentSession(ctx context.Context, sessionID string, u model.AgentSessionUpdate) error {
	var sets []string
	var args []any
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if u.State != nil {
		add("state", string(*u.State))
		if *u.State == model.AgentStarting {
			// A host that is about to start was not missing.
			sets = append(sets, "host_missed = 0")
		}
		if *u.State == model.AgentFinished {
			sets = append(sets, "resume_at = ''")
			// state_detail explains failed and stopped only. An explicit
			// detail in the same update still wins.
			if u.StateDetail == nil {
				sets = append(sets, "state_detail = ''")
			}
		}
	}
	if u.StateDetail != nil {
		add("state_detail", *u.StateDetail)
	}
	if u.HostPID != nil {
		add("host_pid", *u.HostPID)
	}
	if u.HostSeenAt != nil {
		add("host_seen_at", formatTime(*u.HostSeenAt))
	}
	if u.WorktreePath != nil {
		add("worktree_path", *u.WorktreePath)
	}
	if u.Branch != nil {
		add("branch", *u.Branch)
	}
	if u.BaseCommit != nil {
		add("base_commit", *u.BaseCommit)
	}
	if u.RunnerID != nil {
		add("runner_id", *u.RunnerID)
		// The path of local is the project's, which can change.
		sets = append(sets, `runner_repo_path = COALESCE((SELECT pr.repo_path FROM project_runners pr
			WHERE pr.project_id = agent_sessions.project_id AND pr.runner_id = ? AND pr.runner_id <> 'local'), '')`)
		args = append(args, *u.RunnerID)
	}
	if u.FinishedAt != nil {
		add("finished_at", formatTime(*u.FinishedAt))
	}
	if u.ClearFinishedAt {
		sets = append(sets, "finished_at = NULL")
	}
	add("updated_at", nowString())
	var due *model.AgentAttention
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		a, err := agentSessionByID(tx, sessionID)
		if err != nil {
			return fmt.Errorf("update agent session: %w", err)
		}
		before, err := s.attentionOfSession(tx, a)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE agent_sessions SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, sessionID)...)
		if err != nil {
			return fmt.Errorf("update agent session: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: agent session %s", ErrNotFound, sessionID)
		}
		if u.State != nil && *u.State == model.AgentFinished {
			if err := withdrawMessagesTx(tx, sessionID, sessionFinishedNote); err != nil {
				return err
			}
		}
		if u.RetrySignIn && u.State != nil && *u.State == model.AgentFailed {
			if err := s.scheduleSignInRestart(tx, a); err != nil {
				return err
			}
		}
		after, err := s.attentionOfSession(tx, a)
		if err != nil {
			return err
		}
		// Only the session this write changed may notify. Otherwise finishing
		// a newer session would surface an older failed one as news.
		if pushDue(before, after) && after.SessionID == sessionID {
			due = after
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.notifyAgent(due)
	return nil
}

// scheduleSignInRestart records a sign_in resume on a task session that failed
// before claude's system/init. The resumer then starts a new session instead
// of continuing a conversation that never began. The retries are bounded from
// the first failure of the chain, so sign_in_since is the creation time of the
// oldest session in the unbroken run of such failures that ends at a.
func (s *Store) scheduleSignInRestart(tx *sql.Tx, a *model.AgentSession) error {
	// A chat has no auto resume (design section 2).
	if a.TaskID == nil {
		return nil
	}
	if _, on, err := s.autoResumeTx(tx); err != nil || !on {
		return err
	}
	since := a.CreatedAt
	rows, err := tx.Query(`SELECT created_at, state, state_detail,
			EXISTS (SELECT 1 FROM agent_events e WHERE e.session_id = agent_sessions.id AND e.source = 'claude' AND e.type = 'system/init')
		FROM agent_sessions WHERE task_id = ? AND id <> ? AND (created_at < ? OR (created_at = ? AND id < ?))
		ORDER BY created_at DESC, id DESC`, *a.TaskID, a.ID, formatTime(a.CreatedAt), formatTime(a.CreatedAt), a.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var created, state, detail string
		var started bool
		if err := rows.Scan(&created, &state, &detail, &started); err != nil {
			return err
		}
		if started || state != string(model.AgentFailed) || !signin.Failure(detail) {
			break
		}
		if since, err = parseTime(created); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE agent_sessions SET resume_at = ?, resume_kind = ?, sign_in_since = ? WHERE id = ?`,
		formatTime(time.Now().Add(SignInRetryInterval)), model.ResumeKindSignIn, formatTime(since), a.ID)
	return err
}

// AgentRestartInput returns what the resumer needs to start a new session in
// place of a session that failed before claude started.
func (s *Store) AgentRestartInput(ctx context.Context, sessionID string) (model.AgentRestartInput, error) {
	var in model.AgentRestartInput
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT a.actor, a.backend, a.model, a.effort, a.permission_mode, a.prompt, a.start_trigger, COALESCE(r.name, '')
			FROM agent_sessions a LEFT JOIN runners r ON r.id = a.chosen_runner_id WHERE a.id = ?`, sessionID).
			Scan(&in.Actor, &in.Backend, &in.Model, &in.Effort, &in.PermissionMode, &in.Prompt, &in.Trigger, &in.Runner)
		return notFoundIfNoRows(err, "agent session "+sessionID)
	})
	return in, err
}

// SetAgentAttention marks the session as waiting for the owner because milepost
// stopped reacting to its pull request, and comments why on the task as
// actor milepost. It does nothing when the session is marked already, so a
// repeated poll neither comments nor notifies twice.
func (s *Store) SetAgentAttention(ctx context.Context, sessionID, reason, comment string) error {
	return s.SetAgentAttentionBy(ctx, "milepost", sessionID, reason, comment)
}

// SetAgentAttentionBy is SetAgentAttention with the comment written by actor.
// An empty comment marks the session without commenting, for a caller that
// commented already.
func (s *Store) SetAgentAttentionBy(ctx context.Context, actor, sessionID, reason, comment string) error {
	return s.changeAttention(ctx, sessionID, func(tx *sql.Tx, a *model.AgentSession) error {
		if a.TaskID == nil {
			return fmt.Errorf("%w: agent session %s is a chat", ErrInvalid, sessionID)
		}
		if a.Attention != "" {
			return nil
		}
		if _, err := tx.Exec(`UPDATE agent_sessions SET attention = ?, updated_at = ? WHERE id = ?`,
			reason, nowString(), sessionID); err != nil {
			return fmt.Errorf("set agent attention: %w", err)
		}
		if comment == "" {
			return nil
		}
		t, err := taskByID(tx, *a.TaskID)
		if err != nil {
			return err
		}
		_, err = insertComment(tx, t, actor, comment, nil)
		return err
	})
}

// ClearAgentAttention removes the mark and resets the reaction counters of the
// pull requests the session owns, so that milepost reacts to them afresh once the
// owner has answered. An unmarked session is left alone: the owner also
// replies during turns milepost is waiting on (approving a tool call in a
// resolve turn), and a reset there would make milepost ask again.
func (s *Store) ClearAgentAttention(ctx context.Context, sessionID string) error {
	return s.changeAttention(ctx, sessionID, func(tx *sql.Tx, a *model.AgentSession) error {
		if a.Attention == "" {
			return nil
		}
		if _, err := tx.Exec(`UPDATE agent_sessions SET attention = '', updated_at = ? WHERE id = ?`,
			nowString(), sessionID); err != nil {
			return fmt.Errorf("clear agent attention: %w", err)
		}
		_, err := tx.Exec(`UPDATE pull_requests SET fix_requests = 0, resolve_requests = 0,
				resolve_requested_at = NULL, resolve_head = '', stale_conflict_reads = 0,
				fix_requested_at = NULL, fix_head = '', stale_fix_reads = 0, hold_until = NULL
			WHERE id IN (SELECT p.id FROM pull_requests p JOIN agent_sessions a ON a.id = ?
				WHERE a.task_id = p.task_id AND `+ownedBySQL+`)`, sessionID)
		if err != nil {
			return fmt.Errorf("reset pull request reactions: %w", err)
		}
		return nil
	})
}

// changeAttention runs fn on the session in a transaction and notifies the
// owner afterwards when it moved the task's badge, as UpdateAgentSession does.
func (s *Store) changeAttention(ctx context.Context, sessionID string, fn func(*sql.Tx, *model.AgentSession) error) error {
	var due *model.AgentAttention
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		a, err := agentSessionByID(tx, sessionID)
		if err != nil {
			return fmt.Errorf("agent attention: %w", err)
		}
		before, err := s.attentionOfSession(tx, a)
		if err != nil {
			return err
		}
		if err := fn(tx, a); err != nil {
			return err
		}
		after, err := s.attentionOfSession(tx, a)
		if err != nil {
			return err
		}
		if pushDue(before, after) && after.SessionID == sessionID {
			due = after
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.notifyAgent(due)
	return nil
}

// AgentSessionRepo returns the path of the session's repository on the machine
// the session is on, or "" when there is none, the session (a help chat) has no
// project, or no runner has taken it yet.
func (s *Store) AgentSessionRepo(ctx context.Context, sessionID string) (string, error) {
	var repo sql.NullString
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(
			`SELECT CASE s.runner_id WHEN 'local' THEN p.repo_path ELSE s.runner_repo_path END FROM agent_sessions s
			 LEFT JOIN projects p ON p.id = s.project_id WHERE s.id = ?`, sessionID).Scan(&repo)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: agent session %s", ErrNotFound, sessionID)
		}
		return err
	})
	return repo.String, err
}

// AgentSessionLocalFiles returns the git-ignored file patterns of the
// session's project that are copied into its worktrees.
func (s *Store) AgentSessionLocalFiles(ctx context.Context, sessionID string) ([]string, error) {
	var raw string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(
			`SELECT p.agent_local_files FROM agent_sessions s
			 JOIN projects p ON p.id = s.project_id WHERE s.id = ?`, sessionID).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: agent session %s", ErrNotFound, sessionID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	files := []string{}
	if err := json.Unmarshal([]byte(raw), &files); err != nil {
		return nil, fmt.Errorf("decode agent_local_files: %w", err)
	}
	return files, nil
}

// AppendHostEvent stores an event the server itself observed (for example a
// recreated worktree) with the next seq. The host numbers its own events after
// the larger of last_seq and its spool, so the seq is taken after the largest
// of the stored events, rate_limit_seq (the AgentHostInfo LastSeq basis) and
// minSeq. The caller passes the spool's largest seq as minSeq: a previous host
// may have left events there the server does not have, and reusing their seq
// would make the next host drop them as already sent. It must still run while
// no host runs for the session.
func (s *Store) AppendHostEvent(ctx context.Context, sessionID, typ string, payload json.RawMessage, minSeq int64) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := agentSessionByID(tx, sessionID); err != nil {
			return err
		}
		_, err := tx.Exec(
			`INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at)
			 SELECT ?, s.id, MAX((SELECT COALESCE(MAX(seq), 0) FROM agent_events WHERE session_id = s.id), s.rate_limit_seq, s.spool_seq, ?) + 1, 'host', ?, ?, ?
			 FROM agent_sessions s WHERE s.id = ?`,
			ulid.Make().String(), minSeq, typ, string(payload), nowString(), sessionID)
		return err
	})
}

// RestartStartingDetail marks a restart awaiting its new host start event.
const RestartStartingDetail = "restart_pending_host_start"

// derivedState is the state an event moves a session to. ok is false when the
// event leaves the state alone. stateEvents tells that the session already
// sent a session_state_changed event. background tells that claude reported
// a background task that has not ended.
func derivedState(cur model.AgentState, currentDetail string, ev model.AgentEvent, stateEvents, background bool) (st model.AgentState, detail string, ok bool) {
	if ev.Source == "host" {
		switch ev.Type {
		case "host/start":
			if cur == model.AgentStarting && currentDetail == RestartStartingDetail {
				return model.AgentIdle, "", true
			}
			return model.AgentStarting, "", true
		case "host/exit":
			// A session that already stopped or failed keeps that outcome.
			if cur == model.AgentStopped || cur == model.AgentFailed {
				return "", "", false
			}
			var p struct {
				Message string `json:"message"`
				Reason  string `json:"reason"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			// The host starts its idle timer at a successful result, but a
			// session that sends state events stays running here until its
			// idle event, so the timeout can arrive in any state. Waiting
			// for the owner is not a failure.
			if cur == model.AgentIdle || p.Reason == "idle_timeout" {
				return model.AgentStopped, "", true
			}
			if p.Message == "" {
				p.Message = hostExitDefaultDetail
			}
			return model.AgentFailed, p.Message, true
		}
		return "", "", false
	}
	// session_state_changed is the primary signal, but claude only emits it
	// when CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS is set. The events below
	// imply the same states, so a missing variable cannot leave a session
	// stuck in running with an unanswerable request.
	if ev.Source == "owner" {
		switch ev.Type {
		case "user", "control_response":
			return model.AgentRunning, "", true
		}
		return "", "", false
	}
	if ev.Source != "claude" {
		return "", "", false
	}
	switch {
	case ev.Type == "assistant":
		// A parallel tool call streams its assistant message while an
		// approval is unanswered. Only the owner's response ends the wait.
		if cur == model.AgentRequiresAction {
			return "", "", false
		}
		return model.AgentRunning, "", true
	case ev.Type == "control_request/can_use_tool":
		return model.AgentRequiresAction, "", true
	case ev.Type == "result" || strings.HasPrefix(ev.Type, "result/"):
		// claude ends a turn with a successful result while a background
		// subagent still runs and stays running by its state events, so then
		// only those may say idle. An error result (a usage limit, an
		// interrupt) ends the work either way.
		if stateEvents && resultSucceeded(ev.Payload) {
			return "", "", false
		}
		return model.AgentIdle, "", true
	case ev.Type != "system/session_state_changed":
		return "", "", false
	}
	e, err := stream.Parse(ev.Payload)
	if err != nil {
		return "", "", false
	}
	switch st := model.AgentState(e.State); st {
	case model.AgentIdle:
		// claude ends its turn while a background task (a build, a monitor)
		// still runs and resumes by itself when the task ends, so this idle
		// is not the owner's turn. The running that follows is the signal.
		// If it never comes, the host's idle timeout still stops the session.
		if background {
			return "", "", false
		}
		return st, "", true
	case model.AgentRunning, model.AgentRequiresAction:
		return st, "", true
	}
	return "", "", false
}

// openApprovalCount counts the permission requests of the current turn that
// neither the owner answered nor claude resolved by running the tool (a
// tool_result with the request's tool_use_id). A request without a
// tool_use_id can only be closed by the owner.
func openApprovalCount(tx *sql.Tx, sessionID string) (int, error) {
	var n int
	err := tx.QueryRow(
		`SELECT COUNT(*) FROM agent_events r
		 WHERE r.session_id = ?1 AND r.source = 'claude' AND r.type = 'control_request/can_use_tool'
		   AND r.seq > (SELECT COALESCE(MAX(seq), 0) FROM agent_events
		                WHERE session_id = ?1 AND source = 'claude' AND (type = 'result' OR type LIKE 'result/%'))
		   AND NOT EXISTS (SELECT 1 FROM agent_events o
		                   WHERE o.session_id = r.session_id AND o.source = 'owner' AND o.type = 'control_response'
		                     AND o.seq > r.seq
		                     AND json_extract(o.payload, '$.response.request_id') = json_extract(r.payload, '$.request_id'))
		   AND NOT EXISTS (SELECT 1 FROM agent_events u,
		                     json_each(CASE WHEN json_type(u.payload, '$.message.content') = 'array'
		                                    THEN json_extract(u.payload, '$.message.content') ELSE '[]' END) c
		                   WHERE u.session_id = r.session_id AND u.source = 'claude' AND u.type = 'user'
		                     AND u.seq > r.seq
		                     AND json_extract(c.value, '$.type') = 'tool_result'
		                     AND json_extract(c.value, '$.tool_use_id') = json_extract(r.payload, '$.request.tool_use_id'))`,
		sessionID).Scan(&n)
	return n, err
}

// backgroundTasksRunning reads the task list of a background_tasks_changed
// event. ok is false when the payload is not one.
func backgroundTasksRunning(payload json.RawMessage) (running, ok bool) {
	var p struct {
		Tasks []json.RawMessage `json:"tasks"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return false, false
	}
	return len(p.Tasks) > 0, true
}

// AppendAgentEvents stores events the server has not seen yet (the host
// resends after a failure), records that the host is alive and applies the
// state changes the new events imply, in seq order, in one transaction.
func (s *Store) AppendAgentEvents(ctx context.Context, sessionID string, evs []model.AgentEvent) (int, error) {
	sorted := append([]model.AgentEvent(nil), evs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })
	inserted := 0
	var due *model.AgentAttention
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		a, err := agentSessionByID(tx, sessionID)
		if err != nil {
			return err
		}
		before, err := s.attentionOfSession(tx, a)
		if err != nil {
			return err
		}
		state, detail := a.State, a.StateDetail
		now := nowString()
		var rateSeq int64
		var resumeRaw, resumeKind, signInSince string
		var resumeCount int
		if err := tx.QueryRow(`SELECT rate_limit_seq, resume_at, resume_count, resume_kind, sign_in_since FROM agent_sessions WHERE id = ?`, sessionID).
			Scan(&rateSeq, &resumeRaw, &resumeCount, &resumeKind, &signInSince); err != nil {
			return err
		}
		// A zero resumeAt means none is pending.
		var resumeAt time.Time
		if resumeRaw != "" {
			if resumeAt, err = parseTime(resumeRaw); err != nil {
				return err
			}
		}
		_, resumeOn, err := s.autoResumeTx(tx)
		if err != nil {
			return err
		}
		// Chats have no auto resume (design section 2): the owner continues
		// one by sending a message, so a chat never records a resume time.
		resumeOn = resumeOn && a.TaskID != nil
		var stateEvents bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM agent_events WHERE session_id = ? AND source = 'claude' AND type = 'system/session_state_changed')`,
			sessionID).Scan(&stateEvents); err != nil {
			return err
		}
		var background bool
		var bgPayload string
		// Only the newest list counts. A restarted host starts without the
		// tasks of the old process, so a host/start after the list clears it.
		if err := tx.QueryRow(`SELECT payload FROM agent_events WHERE session_id = ? AND (
				(source = 'claude' AND type = 'system/background_tasks_changed') OR (source = 'host' AND type = 'host/start'))
				ORDER BY seq DESC LIMIT 1`, sessionID).Scan(&bgPayload); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		} else if err == nil {
			background, _ = backgroundTasksRunning(json.RawMessage(bgPayload))
		}
		for _, ev := range sorted {
			var rejected json.RawMessage
			if ev.Source == "claude" && ev.Type == "rate_limit_event" {
				var p struct {
					Info json.RawMessage `json:"rate_limit_info"`
				}
				var info struct {
					Status  string          `json:"status"`
					Windows json.RawMessage `json:"unifiedWindows"`
				}
				if json.Unmarshal(ev.Payload, &p) == nil && json.Unmarshal(p.Info, &info) == nil {
					// The seq guard keeps a resent older event from
					// replacing a newer value.
					if w := bytes.TrimSpace(info.Windows); ev.Seq > rateSeq && len(w) > 0 && w[0] == '{' {
						if _, err := tx.Exec(`UPDATE agent_sessions SET rate_limit = ?, rate_limit_at = ?, rate_limit_seq = ? WHERE id = ?`,
							string(p.Info), now, ev.Seq, sessionID); err != nil {
							return fmt.Errorf("store rate limit: %w", err)
						}
						rateSeq = ev.Seq
					}
					if info.Status == "rejected" {
						rejected = p.Info
					}
					// Allowed events are too frequent to keep as history.
					if info.Status == "allowed" {
						continue
					}
				}
			}
			at := now
			if !ev.CreatedAt.IsZero() {
				at = formatTime(ev.CreatedAt)
			}
			res, err := tx.Exec(
				`INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (session_id, seq) DO NOTHING`,
				ulid.Make().String(), sessionID, ev.Seq, ev.Source, ev.Type, string(ev.Payload), at)
			if err != nil {
				return fmt.Errorf("insert agent event: %w", err)
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				continue
			}
			inserted++
			if a.Backend == model.AgentBackendCodex && ev.Source == "claude" && ev.Type == "system/init" {
				// Codex picks the thread ID itself, so the first init event is
				// where the session learns the ID it resumes with.
				if err := storeConversationID(tx, sessionID, ev.Payload); err != nil {
					return err
				}
			}
			if state == model.AgentFinished {
				continue
			}
			// Only events that were inserted count, so a resent event cannot
			// bring back a resume that a later event cleared.
			switch {
			case rejected != nil:
				if resumeOn {
					resumeAt, resumeKind = resumeFromRejected(rejected, time.Now().UTC()), model.ResumeKindUsageLimit
				}
			case ev.Source == "owner" && (ev.Type == "user" || ev.Type == "control_response"):
				resumeAt = time.Time{}
			case ev.Source == "claude" && (ev.Type == "result" || strings.HasPrefix(ev.Type, "result/")):
				if resultSucceeded(ev.Payload) {
					resumeAt, resumeCount, signInSince = time.Time{}, 0, ""
				} else if signInFailed(ev.Payload) {
					// Checked before the usage limit: the expired login text
					// contains "limit" too.
					if resumeOn && resumeAt.IsZero() {
						at := evTime(ev, time.Now())
						if signInSince == "" {
							signInSince = formatTime(at)
						}
						resumeAt, resumeKind = at.Add(SignInRetryInterval), model.ResumeKindSignIn
					}
				} else if t, ok := resumeFromResult(ev.Payload, evTime(ev, time.Now())); ok && resumeOn && resumeAt.IsZero() {
					resumeAt, resumeKind = t, model.ResumeKindUsageLimit
				}
			}
			if st, d, ok := derivedState(state, detail, ev, stateEvents, background); ok {
				state, detail = st, d
			}
			// Claude can run a tool without waiting for the owner (auto mode
			// resolves the request itself). Its tool_result then proves the
			// request is gone, which only the owner's response did before.
			if state == model.AgentRequiresAction && ev.Source == "claude" && ev.Type == "user" {
				open, err := openApprovalCount(tx, sessionID)
				if err != nil {
					return err
				}
				if open == 0 {
					state, detail = model.AgentRunning, ""
				}
			}
			if ev.Source == "claude" && ev.Type == "system/session_state_changed" {
				stateEvents = true
			}
			switch {
			case ev.Source == "host" && ev.Type == "host/start":
				background = false
			case ev.Source == "claude" && ev.Type == "system/background_tasks_changed":
				if running, ok := backgroundTasksRunning(ev.Payload); ok {
					background = running
				}
			}
		}
		resumeText := ""
		if resumeAt.IsZero() {
			resumeKind = ""
		} else {
			resumeText = formatTime(resumeAt)
		}
		_, err = tx.Exec(`UPDATE agent_sessions SET state = ?, state_detail = ?, host_seen_at = ?, updated_at = ?,
				resume_at = ?, resume_count = ?, resume_kind = ?, sign_in_since = ? WHERE id = ?`,
			string(state), detail, now, now, resumeText, resumeCount, resumeKind, signInSince, sessionID)
		if err != nil {
			return err
		}
		after, err := s.attentionOfSession(tx, a)
		if err != nil {
			return err
		}
		// Only the session this write changed may notify. Otherwise finishing
		// a newer session would surface an older failed one as news.
		if pushDue(before, after) && after.SessionID == sessionID {
			due = after
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	s.notifyAgent(due)
	return inserted, nil
}

// LatestAgentRateLimit returns the plan usage most recently stored for the
// backend (empty means claude): the newer of what any of its sessions reported
// and what a usage refresh read from the CLI. Plan usage is per account, so
// which session reported it does not matter, but each backend has its own
// account and windows. A missing window stays nil.
func (s *Store) LatestAgentRateLimit(ctx context.Context, runnerID, backend string) (model.AgentRateLimit, error) {
	if backend == "" {
		backend = model.AgentBackendClaude
	}
	var out model.AgentRateLimit
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var raw, at string
		err := tx.QueryRow(`SELECT rate_limit, rate_limit_at FROM agent_sessions WHERE rate_limit <> '' AND runner_id = ? AND backend = ?
			ORDER BY rate_limit_at DESC, id DESC LIMIT 1`, runnerID, backend).Scan(&raw, &at)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var snapRaw, snapAt string
		err = tx.QueryRow(`SELECT rate_limit, received_at FROM agent_rate_limit_snapshots WHERE runner_id = ? AND backend = ?`, runnerID, backend).Scan(&snapRaw, &snapAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Stored times share one fixed-width format, so strings order by time.
		if snapRaw != "" && snapAt >= at {
			raw, at = snapRaw, snapAt
		}
		if raw == "" {
			return nil
		}
		// Windows are kept raw so that an unknown or malformed one (claude
		// may add keys whose value is not an object) cannot fail the whole
		// read. Such a window is treated as missing.
		var info struct {
			Windows struct {
				FiveHour json.RawMessage `json:"five_hour"`
				SevenDay json.RawMessage `json:"seven_day"`
			} `json:"unifiedWindows"`
		}
		if err := json.Unmarshal([]byte(raw), &info); err != nil {
			return fmt.Errorf("decode rate limit: %w", err)
		}
		t, err := parseTime(at)
		if err != nil {
			return err
		}
		out.ReceivedAt = &t
		window := func(raw json.RawMessage) *model.RateLimitWindow {
			var w struct {
				Utilization float64 `json:"utilization"`
				ResetsAt    float64 `json:"resetsAt"` // may be fractional
				Status      string  `json:"status"`
			}
			if len(raw) == 0 || json.Unmarshal(raw, &w) != nil {
				return nil
			}
			return &model.RateLimitWindow{Utilization: w.Utilization, ResetsAt: time.Unix(int64(w.ResetsAt), 0).UTC(), Status: w.Status}
		}
		out.FiveHour, out.SevenDay = window(info.Windows.FiveHour), window(info.Windows.SevenDay)
		return nil
	})
	return out, err
}

// StoreAgentRateLimitSnapshot keeps rate_limit_info read from a CLI as the
// backend's newest plan usage (empty means claude).
func (s *Store) StoreAgentRateLimitSnapshot(ctx context.Context, runnerID, backend string, info json.RawMessage) error {
	if backend == "" {
		backend = model.AgentBackendClaude
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		return storeRateLimitTx(tx, runnerID, backend, info, time.Now())
	})
}

// AgentEvents returns events with seq greater than afterSeq, ascending. A
// limit of zero or less returns all of them.
func (s *Store) AgentEvents(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]model.AgentEvent, error) {
	return s.AgentEventsRange(ctx, sessionID, model.AgentEventRange{After: afterSeq, Limit: limit})
}

// AgentEventsRange returns the events selected by r, ascending by seq.
func (s *Store) AgentEventsRange(ctx context.Context, sessionID string, r model.AgentEventRange) ([]model.AgentEvent, error) {
	limit := r.Limit
	if limit <= 0 {
		limit = -1
	}
	order := "ASC"
	if r.Latest {
		order = "DESC"
	}
	out := []model.AgentEvent{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(
			`SELECT session_id, seq, source, type, payload, created_at FROM agent_events
			 WHERE session_id = ? AND seq > ? AND (? = 0 OR seq < ?) ORDER BY seq `+order+` LIMIT ?`,
			sessionID, r.After, r.Before, r.Before, limit)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var e model.AgentEvent
			var payload, created string
			if err := rows.Scan(&e.SessionID, &e.Seq, &e.Source, &e.Type, &payload, &created); err != nil {
				return err
			}
			e.Payload = json.RawMessage(payload)
			if e.CreatedAt, err = parseTime(created); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if r.Latest {
		slices.Reverse(out)
	}
	return out, err
}

// AgentRequestSeq returns the seq of the newest control request event with
// the given request ID, or 0 when there is none. Claude numbers its requests
// per process, so a resumed session can re-use an ID.
func (s *Store) AgentRequestSeq(ctx context.Context, sessionID, requestID string) (int64, error) {
	var seq int64
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(
			`SELECT COALESCE(MAX(seq), 0) FROM agent_events WHERE session_id = ? AND source = 'claude'
			   AND type LIKE 'control_request/%' AND json_extract(payload, '$.request_id') = ?`,
			sessionID, requestID).Scan(&seq)
	})
	return seq, err
}

// PendingAnswerExists reports whether the owner already answered the newest
// request with this ID: an owner response with a greater seq exists.
func (s *Store) PendingAnswerExists(ctx context.Context, sessionID, requestID string) (bool, error) {
	reqSeq, err := s.AgentRequestSeq(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	var n int
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(
			`SELECT COUNT(*) FROM agent_events WHERE session_id = ? AND source = 'owner' AND type = 'control_response'
			   AND seq > ? AND json_extract(payload, '$.response.request_id') = ?`, sessionID, reqSeq, requestID).Scan(&n)
	})
	return n > 0, err
}

// RecordAgentFinish moves the task to the status called status, adds the
// comment and marks every session that is not finished as finished, in one
// transaction. An empty status means the project's first done status, which a
// task already in a done status keeps, and a project without one keeps the
// task where it is. Choosing the task's current status leaves it as is. An
// unknown name is ErrInvalid and changes nothing.
func (s *Store) RecordAgentFinish(ctx context.Context, actor string, id model.DisplayID, comment, status string) (*model.TaskDetail, error) {
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		target := status
		if target == "" && t.StatusCategory != model.CategoryDone {
			err := tx.QueryRow(
				`SELECT name FROM statuses WHERE project_id = ? AND category = ? ORDER BY rank LIMIT 1`,
				t.ProjectID, string(model.CategoryDone)).Scan(&target)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("find done status: %w", err)
			}
		} else if target != "" {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM statuses WHERE project_id = ? AND name = ?`,
				t.ProjectID, target).Scan(&n); err != nil {
				return fmt.Errorf("find status: %w", err)
			}
			if n == 0 {
				return fmt.Errorf("%w: unknown status %q", ErrInvalid, target)
			}
		}
		if target != "" && target != t.StatusName {
			if _, err := updateTaskTx(tx, actor, id, model.UpdateTaskInput{Status: &target}, "", false, moveTarget{}); err != nil {
				return err
			}
		}
		if _, err := insertComment(tx, t, actor, comment, nil); err != nil {
			return err
		}
		sessions, err := queryAgentSessions(tx, `WHERE task_id = ? AND state <> ? ORDER BY created_at, id`,
			t.ID, string(model.AgentFinished))
		if err != nil {
			return err
		}
		now := nowString()
		finished := string(model.AgentFinished)
		for _, a := range sessions {
			if _, err := tx.Exec(`UPDATE agent_sessions SET state = ?, finished_at = ?, updated_at = ?, resume_at = '', state_detail = '' WHERE id = ?`,
				finished, now, now, a.ID); err != nil {
				return fmt.Errorf("finish agent session: %w", err)
			}
			if err := withdrawMessagesTx(tx, a.ID, sessionFinishedNote); err != nil {
				return err
			}
			sid := a.ID
			if err := appendActivity(tx, t.ID, actor, "agent_session", &sid, &finished); err != nil {
				return err
			}
		}
		return appendEvent(tx, actor, "agent_session.finished", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "sessions": len(sessions)})
	})
	if err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}

// WorkingAgentSessions counts the task sessions in starting or running, the
// ones the auto start limit counts (a session waiting for the owner frees its
// slot). Chats are left out: the limit is about work on tasks.
func (s *Store) WorkingAgentSessions(ctx context.Context) (int, error) {
	var n int
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM agent_sessions WHERE kind = 'task' AND state IN ('starting', 'running')`).Scan(&n)
	})
	return n, err
}

// AutoMergeTasks returns the tasks the gated auto-merge looks at: those with
// a stopped task session in a project whose auto_merge is not off, ordered by
// project and number. A sessionID other than "" narrows it to that session's
// task. Whether the task's work can be merged is decided by the caller.
// A session whose latest host exit was the idle timeout is left out: the
// timeout only frees resources while the owner has not answered, so it says
// nothing about the work being finished.
func (s *Store) AutoMergeTasks(ctx context.Context, sessionID string) ([]model.DisplayID, error) {
	out := []model.DisplayID{}
	where, args := "", []any{string(model.AgentStopped), model.AutoMergeOff}
	if sessionID != "" {
		where, args = " AND a.id = ?", append(args, sessionID)
	}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT DISTINCT p.prefix, t.number FROM agent_sessions a
			JOIN tasks t ON t.id = a.task_id
			JOIN projects p ON p.id = t.project_id
			WHERE a.kind = 'task' AND a.state = ? AND p.auto_merge <> ? AND p.archived_at IS NULL
			AND COALESCE((SELECT json_extract(e.payload, '$.reason') FROM agent_events e
				WHERE e.session_id = a.id AND e.source = 'host' AND e.type = 'host/exit'
				ORDER BY e.seq DESC LIMIT 1), '') <> 'idle_timeout'`+where+`
			ORDER BY p.prefix, t.number`, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id model.DisplayID
			if err := rows.Scan(&id.Prefix, &id.Number); err != nil {
				return err
			}
			out = append(out, id)
		}
		return rows.Err()
	})
	return out, err
}

// AutoCloseTasks returns the open tasks the automatic close looks at: those
// with a task session at rest in a project that closes finished tasks, ordered
// by project and number. A sessionID other than "" narrows it to that session's
// task. Whether nothing is left to do is decided by the caller. Unlike
// AutoMergeTasks it lists idle sessions and those the idle timeout stopped: the
// agent's completion record says that the work is finished, not the end of its
// host.
func (s *Store) AutoCloseTasks(ctx context.Context, sessionID string) ([]model.DisplayID, error) {
	var out []model.DisplayID
	where, args := "", []any{string(model.AgentIdle), string(model.AgentStopped),
		string(model.CategoryDone), string(model.CategoryCanceled), string(model.CategoryWaiting)}
	if sessionID != "" {
		where, args = " AND a.id = ?", append(args, sessionID)
	}
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = queryAll(tx, `SELECT DISTINCT p.prefix, t.number FROM agent_sessions a
			JOIN tasks t ON t.id = a.task_id
			JOIN statuses st ON st.id = t.status_id
			JOIN projects p ON p.id = t.project_id
			WHERE a.kind = 'task' AND a.state IN (?, ?) AND st.category NOT IN (?, ?, ?)
			AND p.auto_close_merged = 1 AND p.archived_at IS NULL`+where+`
			ORDER BY p.prefix, t.number`, func(r rowScanner) (*model.DisplayID, error) {
			var id model.DisplayID
			return &id, r.Scan(&id.Prefix, &id.Number)
		}, args...)
		return err
	})
	return out, err
}

// TaskDisplayID returns the display ID of the task with the internal ID.
func (s *Store) TaskDisplayID(ctx context.Context, taskID string) (model.DisplayID, error) {
	var id model.DisplayID
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return notFoundIfNoRows(tx.QueryRow(`SELECT p.prefix, t.number FROM tasks t JOIN projects p ON p.id = t.project_id
			WHERE t.id = ?`, taskID).Scan(&id.Prefix, &id.Number), "task "+taskID)
	})
	return id, err
}

// LastOwnerMessageAt returns when the newest message was given to a session of
// the task, the zero time when there is none.
func (s *Store) LastOwnerMessageAt(ctx context.Context, taskID string) (time.Time, error) {
	var at time.Time
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var last sql.NullString
		err := tx.QueryRow(`SELECT MAX(e.created_at) FROM agent_events e
			JOIN agent_sessions a ON a.id = e.session_id
			WHERE a.task_id = ? AND e.source = 'owner' AND e.type = 'user'`, taskID).Scan(&last)
		if err != nil || !last.Valid {
			return err
		}
		at, err = parseTime(last.String)
		return err
	})
	return at, err
}

// priorityViewOrder is the order of the Priority view, shared by auto start
// and auto resume so both pick work in the same sequence. It needs tasks as t
// and projects as p.
const priorityViewOrder = `CASE WHEN t.priority = '' THEN 1 ELSE 0 END, t.priority, t.rank, p.prefix, t.number`

// openBlockers selects the prerequisites (blocks relations) of task t in its
// own project that are neither done nor canceled. It needs tasks as t.
const openBlockers = `SELECT b.id FROM relations r
	JOIN tasks b ON b.id = r.task_a_id
	JOIN statuses bs ON bs.id = b.status_id
	WHERE r.kind = 'blocks' AND r.task_b_id = t.id AND b.project_id = t.project_id
	  AND bs.category NOT IN ('done', 'canceled')`

// openForeignBlockers is openBlockers for prerequisites in other projects.
// Their branches live in another repository, so they only make t wait.
const openForeignBlockers = `SELECT b.id FROM relations r
	JOIN tasks b ON b.id = r.task_a_id
	JOIN statuses bs ON bs.id = b.status_id
	WHERE r.kind = 'blocks' AND r.task_b_id = t.id AND b.project_id <> t.project_id
	  AND bs.category NOT IN ('done', 'canceled')`

// autoStartCond is what every auto start needs, whatever the time: a todo task
// of an unarchived project with agent_auto_start on and a repository path, its
// own or the one of a runner in its list, without a
// live session and without a label of a work kind the project uses that has
// skip_auto_start set. A task that must wait for a prerequisite is left out:
// one open prerequisite has no branch with a head SHA yet, or more than one is
// open (a branch is cut from one base only; design 2.2 of task dependencies),
// or one in another project is open (cross-project tree design 2.3). It needs
// tasks as t, projects as p and statuses as st.
const autoStartCond = `p.agent_auto_start = 1
			  AND ` + scheduleTemplateCond + `
			  AND (p.repo_path IS NOT NULL
			    OR EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = p.id AND pr.repo_path <> ''))
			  AND p.archived_at IS NULL
			  AND st.category = 'todo'
			  AND NOT EXISTS (SELECT 1 FROM agent_sessions a WHERE a.task_id = t.id AND a.state IN ` + liveStates + `)
			  AND NOT EXISTS (SELECT 1 FROM task_labels tl
			    JOIN labels l ON l.id = tl.label_id
			    JOIN work_kinds wk ON lower(wk.name) = lower(l.name) AND wk.skip_auto_start = 1
			    WHERE tl.task_id = t.id
			      AND EXISTS (SELECT 1 FROM json_each(p.work_kinds) j WHERE lower(j.value) = lower(wk.name)))
			  AND NOT EXISTS (` + openForeignBlockers + `)
			  AND (SELECT COUNT(*) FROM (` + openBlockers + `)) <= 1
			  AND NOT EXISTS (SELECT 1 FROM (` + openBlockers + `) ob
			    WHERE NOT EXISTS (SELECT 1 FROM task_branches tb WHERE tb.task_id = ob.id AND tb.head_sha <> ''))`

// AutoStartCandidates returns the tasks that meet autoStartCond, in the order
// of the Priority view. Tasks with a scheduled session created at or after
// triedSince (tried in this period, also before a restart) are left out.
func (s *Store) AutoStartCandidates(ctx context.Context, triedSince time.Time) ([]model.AutoStartCandidate, error) {
	return s.autoStartCandidates(ctx, `''`, ``, `NOT EXISTS (SELECT 1 FROM agent_sessions a WHERE a.task_id = t.id
			    AND a.start_trigger = ? AND a.created_at >= ?)`, model.AgentTriggerSchedule, formatTime(triedSince))
}

// autoStartCandidates lists the tasks that meet autoStartCond and cond.
// releasedBy is the SQL expression for ReleasedBy, and join adds the tables it
// and cond need.
func (s *Store) autoStartCandidates(ctx context.Context, releasedBy, join, cond string, args ...any) ([]model.AutoStartCandidate, error) {
	out := []model.AutoStartCandidate{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT p.prefix, t.number, t.title, COALESCE(p.repo_path, ''), p.launch_template, COALESCE(p.refine_language, ''), t.id, p.work_kinds, `+releasedBy+`
			FROM tasks t
			JOIN projects p ON p.id = t.project_id
			JOIN statuses st ON st.id = t.status_id
			`+join+`
			WHERE `+autoStartCond+`
			  AND `+cond+`
			ORDER BY `+priorityViewOrder, args...)
		if err != nil {
			return fmt.Errorf("auto start candidates: %w", err)
		}
		var taskIDs, projectKinds []string
		for rows.Next() {
			var c model.AutoStartCandidate
			var taskID, kinds string
			if err := rows.Scan(&c.Prefix, &c.DisplayID.Number, &c.Title, &c.RepoPath, &c.LaunchTemplate, &c.Language, &taskID, &kinds, &c.ReleasedBy); err != nil {
				_ = rows.Close()
				return err
			}
			c.DisplayID.Prefix = c.Prefix
			out = append(out, c)
			taskIDs = append(taskIDs, taskID)
			projectKinds = append(projectKinds, kinds)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		// After the rows are closed: one result set at a time on the transaction.
		for i := range out {
			text, err := agentWorkKindInstructionsTx(tx, projectKinds[i], taskIDs[i])
			if err != nil {
				return err
			}
			out[i].WorkKindInstructions = text
		}
		return nil
	})
	return out, err
}

// AgentFirstResult returns the first result event of a session. isError is
// true when it has is_error set or a subtype other than success; detail is
// its result text, or the subtype when there is no text.
func (s *Store) AgentFirstResult(ctx context.Context, sessionID string) (found, isError bool, detail string, err error) {
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		var flag int
		var subtype, text string
		err := tx.QueryRow(`SELECT COALESCE(json_extract(payload, '$.is_error'), 0),
				COALESCE(json_extract(payload, '$.subtype'), ''), COALESCE(json_extract(payload, '$.result'), '')
			FROM agent_events WHERE session_id = ? AND source = 'claude' AND (type = 'result' OR type LIKE 'result/%')
			ORDER BY seq LIMIT 1`, sessionID).Scan(&flag, &subtype, &text)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		isError = flag != 0 || subtype != "success"
		detail = text
		if detail == "" {
			detail = subtype
		}
		return nil
	})
	return found, isError, detail, err
}

// backendOrClaude is the stored backend: an empty request means Claude Code.
func backendOrClaude(b string) string {
	if b = strings.TrimSpace(b); b == "" {
		return model.AgentBackendClaude
	}
	return b
}

// storeConversationID saves the session_id of an init event as the session's
// conversation ID, only while none is stored: a resumed thread keeps its ID.
// An init event without one leaves the stored value alone.
func storeConversationID(tx *sql.Tx, sessionID string, payload []byte) error {
	var p struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(payload, &p) != nil || p.SessionID == "" {
		return nil
	}
	_, err := tx.Exec(`UPDATE agent_sessions SET conversation_id = ? WHERE id = ? AND conversation_id = ''`, p.SessionID, sessionID)
	return err
}

// Prerequisites returns the tasks of the same project that block the given
// task, ordered by display ID. Prerequisites in other projects are left out:
// their branches belong to another repository and can be no base. Branch and
// HeadSHA are the newest recorded branch that has a head SHA, empty when there
// is none.
func (s *Store) Prerequisites(ctx context.Context, id model.DisplayID) ([]model.Prerequisite, error) {
	out := []model.Prerequisite{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT p.prefix, b.number, b.title, bs.category,
				COALESCE((SELECT tb.branch FROM task_branches tb WHERE tb.task_id = b.id AND tb.head_sha <> ''
				  ORDER BY tb.updated_at DESC, tb.id DESC LIMIT 1), ''),
				COALESCE((SELECT tb.head_sha FROM task_branches tb WHERE tb.task_id = b.id AND tb.head_sha <> ''
				  ORDER BY tb.updated_at DESC, tb.id DESC LIMIT 1), '')
			FROM relations r
			JOIN tasks b ON b.id = r.task_a_id
			JOIN projects p ON p.id = b.project_id
			JOIN statuses bs ON bs.id = b.status_id
			WHERE r.kind = 'blocks' AND r.task_b_id = ? AND b.project_id = ?
			ORDER BY p.prefix, b.number`, t.ID, t.ProjectID)
		if err != nil {
			return fmt.Errorf("prerequisites: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var pr model.Prerequisite
			var prefix string
			var number int64
			if err := rows.Scan(&prefix, &number, &pr.Title, &pr.Category, &pr.Branch, &pr.HeadSHA); err != nil {
				return err
			}
			pr.DisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
			out = append(out, pr)
		}
		return rows.Err()
	})
	return out, err
}

// AgentRewindPoint finds the owner's last message in the session's events and
// the conversation entry before it, which a rewind resumes at. Events a
// earlier rewind hid do not count: their entries no longer exist in claude's
// transcript. ErrInvalid says why there is nothing to rewind to.
func (s *Store) AgentRewindPoint(ctx context.Context, sessionID string) (*model.AgentRewindPoint, error) {
	var out model.AgentRewindPoint
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		if _, err := agentSessionByID(tx, sessionID); err != nil {
			return err
		}
		err := tx.QueryRow(
			`SELECT seq FROM agent_events WHERE session_id = ? AND source = 'owner' AND type = 'user'
			 ORDER BY seq DESC LIMIT 1`, sessionID).Scan(&out.OwnerSeq)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: the session has no message to rewind", ErrInvalid)
		}
		if err != nil {
			return err
		}
		// claude echoes the message (--replay-user-messages) with the UUID it
		// stored it under.
		var uuid sql.NullString
		err = tx.QueryRow(
			`SELECT json_extract(payload, '$.uuid') FROM agent_events
			 WHERE session_id = ? AND source = 'claude' AND type = 'user' AND seq > ?
			   AND json_extract(payload, '$.isReplay') = 1
			 ORDER BY seq LIMIT 1`, sessionID, out.OwnerSeq).Scan(&uuid)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !uuid.Valid || uuid.String == "" {
			return fmt.Errorf("%w: claude has not recorded the message yet", ErrInvalid)
		}
		out.PromptUUID = uuid.String
		var prev sql.NullString
		err = tx.QueryRow(
			`SELECT json_extract(e.payload, '$.uuid') FROM agent_events e
			 WHERE e.session_id = ? AND e.source = 'claude' AND e.type IN ('assistant', 'user') AND e.seq < ?
			   AND json_extract(e.payload, '$.uuid') IS NOT NULL
			   AND json_extract(e.payload, '$.parent_tool_use_id') IS NULL
			   AND NOT EXISTS (SELECT 1 FROM agent_events r WHERE r.session_id = e.session_id
			     AND r.type = 'host/rewind' AND r.seq > e.seq AND json_extract(r.payload, '$.from_seq') <= e.seq
			     AND NOT EXISTS (SELECT 1 FROM agent_events f WHERE f.session_id = r.session_id
			       AND f.type = 'host/rewind_failed' AND json_extract(f.payload, '$.rewind_seq') = r.seq))
			 ORDER BY e.seq DESC LIMIT 1`, sessionID, out.OwnerSeq).Scan(&prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !prev.Valid || prev.String == "" {
			return fmt.Errorf("%w: the first message of a conversation cannot be rewound", ErrInvalid)
		}
		out.ResumeAt = prev.String
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// AgentOpenRewind returns the newest host/rewind event that no
// host/rewind_failed event called off, or nil when there is none.
func (s *Store) AgentOpenRewind(ctx context.Context, sessionID string) (*model.AgentOpenRewind, error) {
	var out model.AgentOpenRewind
	found := false
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		if _, err := agentSessionByID(tx, sessionID); err != nil {
			return err
		}
		err := tx.QueryRow(
			`SELECT r.seq FROM agent_events r
			 WHERE r.session_id = ? AND r.type = 'host/rewind'
			   AND NOT EXISTS (SELECT 1 FROM agent_events f WHERE f.session_id = r.session_id
			     AND f.type = 'host/rewind_failed' AND json_extract(f.payload, '$.rewind_seq') = r.seq)
			 ORDER BY r.seq DESC LIMIT 1`, sessionID).Scan(&out.Seq)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return tx.QueryRow(
			`SELECT EXISTS (SELECT 1 FROM agent_events WHERE session_id = ? AND seq > ? AND source = 'host' AND type = 'host/start'),
			        EXISTS (SELECT 1 FROM agent_events WHERE session_id = ? AND seq > ? AND source = 'claude' AND type = 'system/init')`,
			sessionID, out.Seq, sessionID, out.Seq).Scan(&out.Started, &out.Inited)
	})
	if err != nil || !found {
		return nil, err
	}
	return &out, nil
}

// WorktreeSessions returns, for every worktree path that a task session of the
// runner recorded, the newest session with its task, keyed by the recorded path. The
// disk screen uses it to say whose worktree a directory is.
func (s *Store) WorktreeSessions(ctx context.Context, runnerID string) (map[string]model.WorktreeSession, error) {
	out := map[string]model.WorktreeSession{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		// Oldest first, so a path reused by a later session ends up with it.
		rows, err := tx.Query(`SELECT a.worktree_path, a.id, t.id, p.prefix, t.number, t.title, st.name, st.category, a.state
			FROM agent_sessions a
			JOIN tasks t ON t.id = a.task_id
			JOIN projects p ON p.id = t.project_id
			JOIN statuses st ON st.id = t.status_id
			WHERE a.kind = 'task' AND a.worktree_path <> '' AND a.runner_id = ?
			ORDER BY a.created_at, a.id`, runnerID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var w model.WorktreeSession
			var prefix string
			var number int64
			var state string
			if err := rows.Scan(&w.WorktreePath, &w.SessionID, &w.TaskID, &prefix, &number, &w.TaskTitle, &w.TaskStatus, &w.TaskStatusCategory, &state); err != nil {
				return err
			}
			w.TaskDisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
			w.State = model.AgentState(state)
			out[w.WorktreePath] = w
		}
		return rows.Err()
	})
	return out, err
}
