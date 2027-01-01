package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// rateLimitRejectedQuery reads across every session, so it relies on the
// partial index idx_agent_events_rate_limit to skip the other events.
const rateLimitRejectedQuery = `SELECT COALESCE(json_extract(e.payload, '$.rate_limit_info.resetsAt'), 0)
	FROM agent_events e JOIN agent_sessions a ON a.id = e.session_id
	WHERE e.type = 'rate_limit_event' AND a.runner_id = ? AND a.backend = ?
	  AND json_extract(e.payload, '$.rate_limit_info.status') = 'rejected'
	  AND (e.created_at >= ? OR COALESCE(json_extract(e.payload, '$.rate_limit_info.resetsAt'), 0) > ?)`

// AgentRateLimitRejectedUntil reports whether any session of the backend
// (empty means claude) stored a rejected rate_limit_event at or after since,
// or an earlier one whose reset time is still ahead: a limit hit before the
// caller's period began still holds.
// until is the latest reset time those events name; it is the zero time when
// none names a usable one, and the caller then counts the limit as lasting as
// long as it cares about.
func (s *Store) AgentRateLimitRejectedUntil(ctx context.Context, since time.Time, runnerID, backend string) (found bool, until time.Time, err error) {
	if backend == "" {
		backend = model.AgentBackendClaude
	}
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(rateLimitRejectedQuery,
			runnerID, backend, formatTime(since), time.Now().Unix())
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var reset float64 // may be fractional
			if err := rows.Scan(&reset); err != nil {
				return err
			}
			found = true
			if t := time.Unix(int64(reset), 0).UTC(); reset > 0 && t.After(until) {
				until = t
			}
		}
		return rows.Err()
	})
	return found, until, err
}

// DiscardAutoStart undoes an auto start whose first turn hit the usage limit,
// so the task can be started again on another backend: it deletes the
// session (its events cascade), the branch record and the start comment, and
// puts the task back in the status it had before the start, unless somebody
// moved it since. Stopping the host and removing the worktree is the caller's
// job and has to happen first. actor is the one the start was written as.
func (s *Store) DiscardAutoStart(ctx context.Context, actor, sessionID string) error {
	return s.discardStart(ctx, actor, sessionID, true)
}

// DiscardStart undoes a start that was canceled before its agent ran, whoever
// made it, in the same way.
func (s *Store) DiscardStart(ctx context.Context, actor, sessionID string) error {
	return s.discardStart(ctx, actor, sessionID, false)
}

func (s *Store) discardStart(ctx context.Context, actor, sessionID string, autoOnly bool) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var taskID, createdAt, trigger string
		err := tx.QueryRow(`SELECT task_id, created_at, start_trigger FROM agent_sessions WHERE id = ? AND task_id IS NOT NULL`, sessionID).
			Scan(&taskID, &createdAt, &trigger)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if autoOnly && trigger != model.AgentTriggerSchedule {
			return fmt.Errorf("%w: agent session %s was not auto started", ErrInvalid, sessionID)
		}
		// The first status change the start made is the one to undo.
		var from, to string
		err = tx.QueryRow(`SELECT COALESCE(old_value, ''), COALESCE(new_value, '') FROM activity
			WHERE task_id = ? AND field = 'status' AND actor = ? AND at >= ? ORDER BY at, id LIMIT 1`,
			taskID, actor, createdAt).Scan(&from, &to)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Going back to todo drops the release, but this is the same start going on
		// with another backend.
		var blocker, released string
		err = tx.QueryRow(`SELECT blocker_id, created_at FROM auto_start_releases WHERE task_id = ?`, taskID).Scan(&blocker, &released)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if from != "" {
			t, err := taskByID(tx, taskID)
			if err != nil {
				return err
			}
			if t.StatusName == to {
				id, err := model.ParseDisplayID(t.DisplayID)
				if err != nil {
					return err
				}
				if _, err := updateTaskTx(tx, actor, id, model.UpdateTaskInput{Status: &from}, "", false, moveTarget{}); err != nil {
					return err
				}
			}
		}
		if blocker != "" {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO auto_start_releases (task_id, blocker_id, created_at) VALUES (?, ?, ?)`,
				taskID, blocker, released); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM comments WHERE task_id = ? AND actor = ? AND instr(body, ?) > 0`,
			taskID, actor, "`"+sessionID+"`"); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM task_branches WHERE task_id = ? AND agent_id = ?`, taskID, sessionID); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM agent_sessions WHERE id = ?`, sessionID)
		return err
	})
}
