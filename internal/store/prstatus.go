package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const prStatusCols = `id, task_id, url, number, branch, agent_id, actor, created_at, updated_at,
	state, is_draft, checks, mergeable, checked_at, watch_until,
	head_sha, rerun_sha, fix_requests, resolve_requests, resolve_requested_at, resolve_head, stale_conflict_reads,
	fix_requested_at, fix_head, stale_fix_reads, hold_until`

// scanPullRequestStatus reads a row selected with prStatusCols. Watching is
// derived against now so callers never see a stale flag.
func scanPullRequestStatus(r rowScanner, now time.Time) (*model.PullRequest, error) {
	var p model.PullRequest
	var created, updated string
	var draft sql.NullInt64
	var checkedAt, watchUntil, resolveAt, fixAt, holdUntil sql.NullString
	if err := r.Scan(&p.ID, &p.TaskID, &p.URL, &p.Number, &p.Branch, &p.AgentID, &p.Actor, &created, &updated,
		&p.State, &draft, &p.Checks, &p.Mergeable, &checkedAt, &watchUntil,
		&p.HeadSHA, &p.Reaction.RerunSHA, &p.Reaction.FixRequests, &p.Reaction.ResolveRequests, &resolveAt,
		&p.Reaction.ResolveHead, &p.Reaction.StaleConflictReads,
		&fixAt, &p.Reaction.FixHead, &p.Reaction.StaleFixReads, &holdUntil); err != nil {
		return nil, err
	}
	var err error
	if p.CreatedAt, p.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	p.IsDraft = draft.Int64 != 0
	if checkedAt.Valid {
		t, err := parseTime(checkedAt.String)
		if err != nil {
			return nil, err
		}
		p.CheckedAt = &t
	}
	if watchUntil.Valid {
		t, err := parseTime(watchUntil.String)
		if err != nil {
			return nil, err
		}
		p.WatchUntil = &t
		p.Watching = t.After(now)
	}
	if resolveAt.Valid {
		t, err := parseTime(resolveAt.String)
		if err != nil {
			return nil, err
		}
		p.Reaction.ResolveRequestedAt = &t
	}
	if fixAt.Valid {
		t, err := parseTime(fixAt.String)
		if err != nil {
			return nil, err
		}
		p.Reaction.FixRequestedAt = &t
	}
	if holdUntil.Valid {
		t, err := parseTime(holdUntil.String)
		if err != nil {
			return nil, err
		}
		p.Reaction.HoldUntil = &t
	}
	return &p, nil
}

// ListWatchedPullRequests returns the pull requests whose watch or hold has
// not ended at now, oldest first. A hold keeps a pull request listed while
// milepost waits on an agent or on CI, even after watch_until has passed;
// Watching stays derived from watch_until alone.
func (s *Store) ListWatchedPullRequests(ctx context.Context, now time.Time) ([]model.PullRequest, error) {
	out := []model.PullRequest{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT `+prStatusCols+` FROM pull_requests
			WHERE watch_until > ? OR hold_until > ? ORDER BY created_at, id`, formatTime(now), formatTime(now))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			p, err := scanPullRequestStatus(rows, now)
			if err != nil {
				return err
			}
			out = append(out, *p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetPullRequest returns one pull request by its ID.
func (s *Store) GetPullRequest(ctx context.Context, prID string) (*model.PullRequest, error) {
	var p *model.PullRequest
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		p, err = scanPullRequestStatus(tx.QueryRow(`SELECT `+prStatusCols+` FROM pull_requests WHERE id = ?`, prID), time.Now())
		return notFoundIfNoRows(err, "pull request "+prID)
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// RecordPullRequestCheck stores a status reading. It deliberately leaves
// updated_at alone and writes no activity or event: status polling is not an
// edit, and it would otherwise flood the feed. A merged or closed pull
// request is final, so its watch and hold end. A deleted row is not an error because
// the pull request may be unlinked while a check is in flight.
func (s *Store) RecordPullRequestCheck(ctx context.Context, prID string, c model.PRCheck, at time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		draft := 0
		if c.IsDraft {
			draft = 1
		}
		_, err := tx.Exec(`UPDATE pull_requests SET state = ?, is_draft = ?, checks = ?, mergeable = ?, checked_at = ?, head_sha = ?,
			watch_until = CASE WHEN ? IN (?, ?) THEN NULL ELSE watch_until END,
			hold_until = CASE WHEN ? IN (?, ?) THEN NULL ELSE hold_until END
			WHERE id = ?`,
			c.State, draft, c.Checks, c.Mergeable, formatTime(at), c.HeadSHA,
			c.State, model.PRStateMerged, model.PRStateClosed,
			c.State, model.PRStateMerged, model.PRStateClosed, prID)
		if err != nil {
			return err
		}
		return syncBranchHead(tx, prID, c.HeadSHA)
	})
}

// syncBranchHead copies a pull request's head SHA to the task_branches row of
// its branch. Without it a prerequisite task whose work sits in a pull request
// has no head SHA until it finishes, and auto start (which needs one) cannot
// start its dependents overnight. Only an existing row is updated: a pull
// request opened outside a milepost session, or one recorded without a branch,
// leaves task_branches alone. Like the check itself it writes no activity or
// event. A new SHA clears merge_commit, which is only final for the SHA it was
// computed from (same rule as RecordBranch).
func syncBranchHead(tx *sql.Tx, prID, head string) error {
	sha, err := normalizeHeadSHA(head)
	if err != nil || sha == "" {
		return nil // an unreadable head must not erase a recorded one
	}
	_, err = tx.Exec(`UPDATE task_branches SET
			merge_commit = CASE WHEN head_sha <> ? THEN '' ELSE merge_commit END,
			head_sha = ?
		WHERE head_sha <> ?
		  AND (task_id, branch) IN (SELECT task_id, branch FROM pull_requests WHERE id = ? AND branch <> '')`,
		sha, sha, sha, prID)
	return err
}

// StopPullRequestWatch ends the watch of a pull request.
func (s *Store) StopPullRequestWatch(ctx context.Context, prID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE pull_requests SET watch_until = NULL WHERE id = ?`, prID)
		return err
	})
}

// PausePullRequestWatch moves the end of the watch and of the hold of a pull
// request by the time in which nobody could ask GitHub about it.
func (s *Store) PausePullRequestWatch(ctx context.Context, prID string, by time.Duration) error {
	if by <= 0 {
		return nil
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		ends := make([]sql.NullString, 2)
		err := tx.QueryRow(`SELECT watch_until, hold_until FROM pull_requests WHERE id = ?`, prID).Scan(&ends[0], &ends[1])
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		for i := range ends {
			if !ends[i].Valid {
				continue
			}
			t, err := parseTime(ends[i].String)
			if err != nil {
				return err
			}
			ends[i].String = formatTime(t.Add(by))
		}
		_, err = tx.Exec(`UPDATE pull_requests SET watch_until = ?, hold_until = ? WHERE id = ?`, ends[0], ends[1], prID)
		return err
	})
}

// TaskProjectID returns the ID of the project of a task.
func (s *Store) TaskProjectID(ctx context.Context, taskID string) (string, error) {
	var id string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return notFoundIfNoRows(tx.QueryRow(`SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&id), "task "+taskID)
	})
	return id, err
}

// SavePullRequestReaction overwrites the reaction state of a pull request.
// Like a status reading it leaves updated_at alone. A deleted row is not an
// error, for the same reason as in RecordPullRequestCheck.
func (s *Store) SavePullRequestReaction(ctx context.Context, prID string, r model.PRReaction) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var resolveAt, fixAt, hold any
		if r.ResolveRequestedAt != nil {
			resolveAt = formatTime(*r.ResolveRequestedAt)
		}
		if r.FixRequestedAt != nil {
			fixAt = formatTime(*r.FixRequestedAt)
		}
		if r.HoldUntil != nil {
			hold = formatTime(*r.HoldUntil)
		}
		_, err := tx.Exec(`UPDATE pull_requests SET rerun_sha = ?, fix_requests = ?, resolve_requests = ?,
			resolve_requested_at = ?, resolve_head = ?, stale_conflict_reads = ?,
			fix_requested_at = ?, fix_head = ?, stale_fix_reads = ?, hold_until = ? WHERE id = ?`,
			r.RerunSHA, r.FixRequests, r.ResolveRequests, resolveAt, r.ResolveHead, r.StaleConflictReads,
			fixAt, r.FixHead, r.StaleFixReads, hold, prID)
		return err
	})
}

// RestartPullRequestWatch starts a new watch window of the configured length.
// It does nothing when watching is off, and reports whether watching is on.
func (s *Store) RestartPullRequestWatch(ctx context.Context, prID string) (bool, error) {
	on := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		minutes, err := prWatchMinutesTx(tx)
		if err != nil || minutes <= 0 {
			return err
		}
		on = true
		_, err = tx.Exec(`UPDATE pull_requests SET watch_until = ? WHERE id = ?`,
			formatTime(time.Now().Add(time.Duration(minutes)*time.Minute)), prID)
		return err
	})
	return on, err
}

// ownedBySQL is the belongsTo rule of internal/agent in SQL: a pull request
// belongs to a session when it carries the session's ID or its branch.
// Expects the aliases p (pull_requests) and a (agent_sessions).
const ownedBySQL = `(p.agent_id = a.id OR (a.branch <> '' AND p.branch = a.branch))`

// RestartSiblingPullRequestWatches restarts the watch of the other pull
// requests in the task's project that an unfinished session owns. A merge or a
// push changes what its siblings conflict with, so they must be read again
// soon even if their own window ended.
func (s *Store) RestartSiblingPullRequestWatches(ctx context.Context, taskID, exceptPRID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		minutes, err := prWatchMinutesTx(tx)
		if err != nil || minutes <= 0 {
			return err
		}
		_, err = tx.Exec(`UPDATE pull_requests SET watch_until = ? WHERE id <> ?
			AND COALESCE(state, '') NOT IN (?, ?)
			AND task_id IN (SELECT id FROM tasks WHERE project_id = (SELECT project_id FROM tasks WHERE id = ?))
			AND EXISTS (SELECT 1 FROM agent_sessions a, pull_requests p
				WHERE p.id = pull_requests.id AND a.task_id = p.task_id AND a.state <> 'finished' AND `+ownedBySQL+`)`,
			formatTime(time.Now().Add(time.Duration(minutes)*time.Minute)), exceptPRID,
			model.PRStateMerged, model.PRStateClosed, taskID)
		return err
	})
}

// PullRequestOwner returns the newest unfinished session of the pull
// request's task that owns it (nil when none), and whether the task is done
// or canceled by the category of its status.
func (s *Store) PullRequestOwner(ctx context.Context, prID string) (*model.AgentSession, bool, error) {
	var owner *model.AgentSession
	var closed bool
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var taskID, category string
		err := tx.QueryRow(`SELECT p.task_id, st.category FROM pull_requests p
			JOIN tasks t ON t.id = p.task_id JOIN statuses st ON st.id = t.status_id WHERE p.id = ?`, prID).Scan(&taskID, &category)
		if err != nil {
			return notFoundIfNoRows(err, "pull request "+prID)
		}
		closed = model.Category(category).IsFinished()
		owner, err = scanAgentSession(tx.QueryRow(`SELECT `+agentSessionCols+` FROM agent_sessions WHERE id = (
			SELECT a.id FROM agent_sessions a, pull_requests p
			WHERE p.id = ? AND a.task_id = p.task_id AND a.state <> 'finished' AND `+ownedBySQL+`
			ORDER BY a.created_at DESC, a.id DESC LIMIT 1)`, prID))
		if errors.Is(err, sql.ErrNoRows) {
			owner, err = nil, nil
		}
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return owner, closed, nil
}

// AgentTurnEndedAfter reports whether the turn that took a message sent at t
// has ended: the claude stream has a result event after the first message
// the host delivered at or after t (an owner user event, recorded when it is
// written to claude). Comparing seq rather than time keeps the end of a turn
// that was already running when the message was sent, but uploaded later,
// from counting. A session that is running or starting again has not ended
// its work whatever it reported: claude can emit an empty result for a
// message that arrives during a background wait and carry on.
func (s *Store) AgentTurnEndedAfter(ctx context.Context, sessionID string, t time.Time) (bool, error) {
	var ok bool
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM agent_events WHERE session_id = ? AND source = 'claude'
			AND (type = 'result' OR type LIKE 'result/%')
			AND seq > (SELECT MIN(seq) FROM agent_events WHERE session_id = ? AND source = 'owner' AND type = 'user'
				AND created_at >= ?))
			AND (SELECT state FROM agent_sessions WHERE id = ?) NOT IN ('running', 'starting')`,
			sessionID, sessionID, formatTime(t), sessionID).Scan(&ok)
	})
	return ok, err
}

// loadPRBadges returns the pull requests of the given tasks by task ID,
// oldest first, in one query so a list page costs one round trip.
func loadPRBadges(tx *sql.Tx, taskIDs []string) (map[string][]model.PRBadge, error) {
	out := map[string][]model.PRBadge{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		args[i] = id
	}
	now := time.Now()
	rows, err := tx.Query(`SELECT task_id, number, url, state, is_draft, checks, mergeable, checked_at, watch_until
		FROM pull_requests WHERE task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")+`)
		ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID string
		var b model.PRBadge
		var draft sql.NullInt64
		var checkedAt, watchUntil sql.NullString
		if err := rows.Scan(&taskID, &b.Number, &b.URL, &b.State, &draft, &b.Checks, &b.Mergeable, &checkedAt, &watchUntil); err != nil {
			return nil, err
		}
		b.IsDraft = draft.Int64 != 0
		if checkedAt.Valid {
			t, err := parseTime(checkedAt.String)
			if err != nil {
				return nil, err
			}
			b.CheckedAt = &t
		}
		if watchUntil.Valid {
			t, err := parseTime(watchUntil.String)
			if err != nil {
				return nil, err
			}
			b.Watching = t.After(now)
		}
		out[taskID] = append(out[taskID], b)
	}
	return out, rows.Err()
}
