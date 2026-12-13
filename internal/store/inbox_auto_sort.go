package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// SortAutoStartCandidates returns the inbox tasks that automatic sorting
// should start on (inbox design 5.4), at most limit of them, the oldest edit
// first: tasks in a backlog category status of the inbox when it sorts
// automatically, whose title and body were last edited at or before the given
// time, and
//   - that no sort has touched, or whose newest sort succeeded and who had a
//     title or body edit after it finished. The sort's own rewrite is written
//     before the sort finishes, so it never counts as an edit.
//   - that were edited after the last move, when they were moved into the
//     inbox: a task the owner pulled back does not bounce out again.
//   - that have no open chat about them (openChatCond): the agent of an Ask
//     chat edits the task, which must not move away mid-conversation.
//
// A task whose newest sort is running or failed is not a candidate. A failed
// sort is not retried here; only a missing sign-in is (TakeSortSignInRetries).
func (s *Store) SortAutoStartCandidates(ctx context.Context, before time.Time, limit int) ([]model.DisplayID, error) {
	out := []model.DisplayID{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		const lastEdit = `MAX(t.created_at, COALESCE((SELECT MAX(a.at) FROM activity a
			WHERE a.task_id = t.id AND a.field IN ('title', 'body')), t.created_at))`
		rows, err := tx.Query(
			`SELECT p.prefix, t.number
			   FROM tasks t
			   JOIN projects p ON p.id = t.project_id
			   JOIN statuses st ON st.id = t.status_id
			  WHERE `+scheduleTemplateCond+` AND p.inbox = 1 AND p.inbox_auto_sort = 1 AND p.archived_at IS NULL AND st.category = 'backlog'
			    AND `+lastEdit+` <= ?
			    AND NOT EXISTS (SELECT 1 FROM activity m WHERE m.task_id = t.id AND m.field = 'project' AND m.at >= `+lastEdit+`)
			    AND NOT `+openChatCond("t.id")+`
			    AND (NOT EXISTS (SELECT 1 FROM inbox_sorts x WHERE x.task_id = t.id)
			         OR EXISTS (SELECT 1 FROM inbox_sorts x
			                     WHERE x.task_id = t.id AND x.state = 'succeeded'
			                       AND x.id = (SELECT y.id FROM inbox_sorts y WHERE y.task_id = t.id ORDER BY y.created_at DESC, y.id DESC LIMIT 1)
			                       AND EXISTS (SELECT 1 FROM activity a WHERE a.task_id = t.id AND a.field IN ('title', 'body') AND a.at > x.finished_at)))
			  ORDER BY `+lastEdit+`, t.id
			  LIMIT ?`, formatTime(before), limit)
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
	if err != nil {
		return nil, fmt.Errorf("list sort auto start candidates: %w", err)
	}
	return out, nil
}

// openChatCond is an SQL condition that holds when the task whose ID is the
// column taskID has a chat about it that is not stopped, failed or done
// (repoless chat design 3.5).
func openChatCond(taskID string) string {
	return `EXISTS (SELECT 1 FROM agent_sessions c WHERE c.subject_task_id = ` + taskID + ` AND c.kind = 'chat'
	  AND c.state NOT IN ('stopped', 'failed') AND c.done_at = '')`
}

// SwitchInboxSortBackend moves a running sort to another backend, as an
// automatic run does when its backend is at the usage limit or signed out.
func (s *Store) SwitchInboxSortBackend(ctx context.Context, sortID, backend string) error {
	if !model.ValidRefineBackend(backend) {
		return fmt.Errorf("%w: refine backend %q must be %q or %q", ErrInvalid, backend, model.RefineBackendClaude, model.RefineBackendCodex)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE inbox_sorts SET backend = ? WHERE id = ? AND state = 'running'`, backend, sortID)
		if err != nil {
			return fmt.Errorf("switch inbox sort backend: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: running inbox sort %s", ErrNotFound, sortID)
		}
		return nil
	})
}

// SortRetry is an automatic sort that failed for want of a sign-in and is due
// to be tried again.
type SortRetry struct {
	SortID string
	Task   model.DisplayID
	// Backend is the CLI the failed run used, which the retry uses again.
	Backend string
}

// ScheduleSortSignInRetry plans the next retry of a failed automatic sort: now
// plus SignInRetryInterval. The first call also records when the sign-in
// failures began, which bounds the retries. A row that is not a failed auth
// sort is left alone.
func (s *Store) ScheduleSortSignInRetry(ctx context.Context, sortID string, now time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`UPDATE inbox_sorts
			    SET sign_in_retry_at = ?,
			        sign_in_since = CASE WHEN sign_in_since = '' THEN ? ELSE sign_in_since END
			  WHERE id = ? AND state = 'failed' AND error_kind = 'auth'`,
			formatTime(now.Add(SignInRetryInterval)), formatTime(now), sortID)
		if err != nil {
			return fmt.Errorf("schedule sort sign-in retry: %w", err)
		}
		return nil
	})
}

// TakeSortSignInRetries returns at most limit failed sorts whose retry time has
// come, when each is the newest sort of a backlog task of an inbox that sorts
// automatically. A sort whose first failure is SignInGiveUp old is not
// returned: its schedule is dropped. A task with an open chat about it waits
// until the chat ends, keeping its schedule.
func (s *Store) TakeSortSignInRetries(ctx context.Context, now time.Time, limit int) ([]SortRetry, error) {
	var out []SortRetry
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		out = nil
		rows, err := tx.Query(
			`SELECT x.id, x.backend, x.sign_in_since, p.prefix, t.number
			   FROM inbox_sorts x
			   JOIN tasks t ON t.id = x.task_id
			   JOIN projects p ON p.id = t.project_id
			   JOIN statuses st ON st.id = t.status_id
			  WHERE x.sign_in_retry_at IS NOT NULL AND x.sign_in_retry_at <= ?
			    AND x.state = 'failed' AND x.error_kind = 'auth'
			    AND p.inbox = 1 AND p.inbox_auto_sort = 1 AND p.archived_at IS NULL AND st.category = 'backlog'
			    AND NOT `+openChatCond("t.id")+`
			    AND x.id = (SELECT y.id FROM inbox_sorts y WHERE y.task_id = x.task_id ORDER BY y.created_at DESC, y.id DESC LIMIT 1)
			  ORDER BY x.sign_in_retry_at, x.id`, formatTime(now))
		if err != nil {
			return err
		}
		type due struct {
			since string
			SortRetry
		}
		var dues []due
		for rows.Next() {
			var d due
			if err := rows.Scan(&d.SortID, &d.Backend, &d.since, &d.Task.Prefix, &d.Task.Number); err != nil {
				_ = rows.Close()
				return err
			}
			dues = append(dues, d)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, d := range dues {
			if gaveUp(d.since, now) {
				if _, err := tx.Exec(`UPDATE inbox_sorts SET sign_in_retry_at = NULL WHERE id = ?`, d.SortID); err != nil {
					return fmt.Errorf("stop sort sign-in retry: %w", err)
				}
				continue
			}
			if len(out) < limit {
				out = append(out, d.SortRetry)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("take sort sign-in retries: %w", err)
	}
	return out, nil
}

// StartSortSignInRetry reopens the failed sort that TakeSortSignInRetries
// returned as a running one, on the title and body the task has now. It is the
// same row, so the history does not grow with every attempt. ErrConflict means
// the retry is no longer wanted: a newer sort exists or the schedule was
// dropped.
func (s *Store) StartSortSignInRetry(ctx context.Context, r SortRetry) (*model.InboxSort, error) {
	var out *model.InboxSort
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		x, err := inboxSortByID(tx, r.SortID)
		if err != nil {
			return err
		}
		t, err := taskByID(tx, x.TaskID)
		if err != nil {
			return err
		}
		res, err := tx.Exec(
			`UPDATE inbox_sorts
			    SET state = 'running', error_kind = '', error_detail = '', finished_at = NULL,
			        sign_in_retry_at = NULL, base_title = ?, base_body = ?
			  WHERE id = ? AND state = 'failed' AND error_kind = 'auth' AND sign_in_retry_at IS NOT NULL
			    AND id = (SELECT y.id FROM inbox_sorts y WHERE y.task_id = inbox_sorts.task_id ORDER BY y.created_at DESC, y.id DESC LIMIT 1)`,
			t.Title, t.Body, r.SortID)
		if err != nil {
			return fmt.Errorf("reopen inbox sort: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: inbox sort %s is not waiting for a retry", ErrConflict, r.SortID)
		}
		if err := appendEvent(tx, model.RefineAutoActor, "inbox_sort.started", t.ProjectID, &t.ID, map[string]any{"display_id": t.DisplayID}); err != nil {
			return err
		}
		out, err = inboxSortByID(tx, r.SortID)
		return err
	})
	return out, err
}
