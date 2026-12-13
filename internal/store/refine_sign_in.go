package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// RefineSignInStopComment is what automatic refine writes when the sign-in was
// not restored in SignInGiveUp and it stops retrying.
const RefineSignInStopComment = "Auto refine stopped: the sign-in was not restored within 24 hours."

// SignInRetry is an automatic refine run that failed for want of a sign-in and
// is due to be tried again.
type SignInRetry struct {
	// RefinementID is the failed refinement the retry runs for.
	RefinementID string
	Task         model.DisplayID
	// Backend is the CLI the failed run used, which the retry uses again.
	Backend string
}

// ScheduleSignInRetry plans the next retry of a failed automatic run: now plus
// SignInRetryInterval. The first call for a row also records when the sign-in
// failures began, which bounds the retries. A row that is not a failed auth
// run is left alone.
func (s *Store) ScheduleSignInRetry(ctx context.Context, rid string, now time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`UPDATE refinements
			    SET sign_in_retry_at = ?, updated_at = ?,
			        sign_in_since = CASE WHEN sign_in_since = '' THEN ? ELSE sign_in_since END
			  WHERE id = ? AND state = 'failed' AND error_kind = 'auth'`,
			formatTime(now.Add(SignInRetryInterval)), nowString(), formatTime(now), rid)
		if err != nil {
			return fmt.Errorf("schedule sign-in retry: %w", err)
		}
		return nil
	})
}

// TakeSignInRetries returns at most limit failed runs whose retry time has come,
// for tasks that are still backlog tasks of a project with automatic refine on.
// A run whose first failure is SignInGiveUp old is not returned: its schedule is
// dropped and the stop comment is written instead.
func (s *Store) TakeSignInRetries(ctx context.Context, now time.Time, limit int) ([]SignInRetry, error) {
	var out []SignInRetry
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		out = nil
		rows, err := tx.Query(
			`SELECT r.id, r.task_id, r.backend, r.sign_in_since, p.prefix, t.number
			   FROM refinements r
			   JOIN tasks t ON t.id = r.task_id
			   JOIN projects p ON p.id = t.project_id
			   JOIN statuses st ON st.id = t.status_id
			  WHERE r.sign_in_retry_at IS NOT NULL AND r.sign_in_retry_at <= ?
			    AND r.state = 'failed' AND r.error_kind = 'auth'
			    AND `+scheduleTemplateCond+`
			    AND p.refine_auto_start = 1 AND p.archived_at IS NULL AND st.category = 'backlog'
			  ORDER BY r.sign_in_retry_at, r.id`, formatTime(now))
		if err != nil {
			return err
		}
		type due struct {
			rid, taskID, since string
			SignInRetry
		}
		var dues []due
		for rows.Next() {
			var d due
			if err := rows.Scan(&d.rid, &d.taskID, &d.Backend, &d.since, &d.Task.Prefix, &d.Task.Number); err != nil {
				_ = rows.Close()
				return err
			}
			d.RefinementID = d.rid
			dues = append(dues, d)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, d := range dues {
			if gaveUp(d.since, now) {
				if err := stopSignInRetry(tx, d.rid, d.taskID); err != nil {
					return err
				}
				continue
			}
			if len(out) < limit {
				out = append(out, d.SignInRetry)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("take sign-in retries: %w", err)
	}
	return out, nil
}

// StartSignInRetry starts the retry run for a failed run that TakeSignInRetries
// returned. It is a new running refinement by the automatic refine actor that
// remembers the failed one. ErrConflict means the retry is no longer wanted:
// the owner started a run, or the schedule was dropped.
func (s *Store) StartSignInRetry(ctx context.Context, r SignInRetry) (*model.Refinement, *model.RefineContext, error) {
	return s.startRefinement(ctx, model.RefineAutoActor, r.Backend, r.Task, r.RefinementID)
}

// AbandonSignInRetry ends a retry run that found the CLI still signed out. The
// run is deleted and its origin is scheduled again, so the history and the
// comments do not grow with every attempt. When the origin's first failure is
// SignInGiveUp old, the schedule is dropped and the stop comment is written.
func (s *Store) AbandonSignInRetry(ctx context.Context, rid string, now time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var taskID, origin string
		err := tx.QueryRow(`SELECT task_id, sign_in_origin FROM refinements WHERE id = ? AND state = 'running'`, rid).Scan(&taskID, &origin)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: running refinement %s", ErrNotFound, rid)
		}
		if err != nil {
			return err
		}
		if origin == "" {
			return fmt.Errorf("%w: refinement %s is not a sign-in retry", ErrInvalid, rid)
		}
		var since string
		if err := tx.QueryRow(`SELECT sign_in_since FROM refinements WHERE id = ?`, origin).Scan(&since); err != nil {
			return notFoundIfNoRows(err, "refinement "+origin)
		}
		if _, err := tx.Exec(`DELETE FROM refinements WHERE id = ?`, rid); err != nil {
			return fmt.Errorf("delete sign-in retry: %w", err)
		}
		if gaveUp(since, now) {
			return stopSignInRetry(tx, origin, taskID)
		}
		if _, err := tx.Exec(`UPDATE refinements SET sign_in_retry_at = ?, updated_at = ? WHERE id = ?`,
			formatTime(now.Add(SignInRetryInterval)), nowString(), origin); err != nil {
			return fmt.Errorf("schedule sign-in retry: %w", err)
		}
		t, err := taskByID(tx, taskID)
		if err != nil {
			return err
		}
		// Tells open pages that the card is waiting again instead of running.
		return refinementEvent(tx, model.RefineAutoActor, "refinement.failed", t, origin)
	})
}

// gaveUp reports whether the first sign-in failure, since, is SignInGiveUp old.
// A value that does not parse counts as expired, so a bad row cannot retry for
// ever.
func gaveUp(since string, now time.Time) bool {
	t, err := parseTime(since)
	return err != nil || !now.Before(t.Add(SignInGiveUp))
}

// stopSignInRetry drops the schedule of a failed run and tells the owner.
func stopSignInRetry(tx *sql.Tx, rid, taskID string) error {
	if _, err := tx.Exec(`UPDATE refinements SET sign_in_retry_at = NULL, updated_at = ? WHERE id = ?`, nowString(), rid); err != nil {
		return fmt.Errorf("stop sign-in retry: %w", err)
	}
	t, err := taskByID(tx, taskID)
	if err != nil {
		return err
	}
	if _, err := insertComment(tx, t, model.RefineAutoActor, RefineSignInStopComment, nil); err != nil {
		return err
	}
	return refinementEvent(tx, model.RefineAutoActor, "refinement.failed", t, rid)
}
