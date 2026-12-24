package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/milepost/internal/model"
)

// A release lets the scheduler start a task outside the auto start windows
// because one of its prerequisites was just finished
// (docs/superpowers/specs/2026-12-24-milepost-auto-start-unblocked-design.md).

// ReleasedAutoStartCandidates returns the auto start candidates that a finished
// prerequisite released and that were not auto started since, in the order of
// the Priority view. ReleasedBy names the prerequisite.
func (s *Store) ReleasedAutoStartCandidates(ctx context.Context) ([]model.AutoStartCandidate, error) {
	return s.autoStartCandidates(ctx, `rp.prefix || '-' || rb.number`,
		`JOIN auto_start_releases rel ON rel.task_id = t.id
		 JOIN tasks rb ON rb.id = rel.blocker_id
		 JOIN projects rp ON rp.id = rb.project_id`,
		`p.agent_auto_start_unblocked = 1
		 AND EXISTS (SELECT 1 FROM relations r WHERE r.kind = 'blocks' AND r.task_a_id = rel.blocker_id AND r.task_b_id = t.id)
		 AND NOT EXISTS (SELECT 1 FROM agent_sessions a WHERE a.task_id = t.id
		   AND a.start_trigger = ? AND a.created_at >= rel.created_at)`, model.AgentTriggerSchedule)
}

// DropAutoStartRelease forgets the release of a task whose start failed, so it
// waits for the next window. It is not an error to have none.
func (s *Store) DropAutoStartRelease(ctx context.Context, id model.DisplayID) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return dropReleaseTx(tx, t.ID)
	})
}

func dropReleaseTx(tx *sql.Tx, taskID string) error {
	if _, err := tx.Exec(`DELETE FROM auto_start_releases WHERE task_id = ?`, taskID); err != nil {
		return fmt.Errorf("drop auto start release: %w", err)
	}
	return nil
}

// dropReleasesByTx forgets the releases a prerequisite caused.
func dropReleasesByTx(tx *sql.Tx, blockerID string) error {
	if _, err := tx.Exec(`DELETE FROM auto_start_releases WHERE blocker_id = ?`, blockerID); err != nil {
		return fmt.Errorf("drop auto start releases of prerequisite: %w", err)
	}
	return nil
}

// updateReleasesTx keeps the releases in step with a status change of a task
// that is already stored.
func updateReleasesTx(tx *sql.Tx, taskID string, from, to model.Category) error {
	if to == model.CategoryTodo && from != model.CategoryTodo {
		if err := dropReleaseTx(tx, taskID); err != nil {
			return err
		}
	}
	switch {
	case to.IsFinished() && !from.IsFinished():
		return releaseDependentsTx(tx, taskID)
	case from.IsFinished() && !to.IsFinished():
		return dropReleasesByTx(tx, taskID)
	}
	return nil
}

// releaseDependentsTx records a release for each task that waited for the
// finished prerequisite and is an auto start candidate now.
func releaseDependentsTx(tx *sql.Tx, blockerID string) error {
	cfg, err := autoStartSettingsTx(tx)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		return nil
	}
	if _, err := tx.Exec(`INSERT INTO auto_start_releases (task_id, blocker_id, created_at)
		SELECT t.id, ?, ?
		FROM tasks t
		JOIN projects p ON p.id = t.project_id
		JOIN statuses st ON st.id = t.status_id
		WHERE EXISTS (SELECT 1 FROM relations r WHERE r.kind = 'blocks' AND r.task_a_id = ? AND r.task_b_id = t.id)
		  AND p.agent_auto_start_unblocked = 1
		  AND `+autoStartCond+`
		ON CONFLICT(task_id) DO UPDATE SET blocker_id = excluded.blocker_id, created_at = excluded.created_at`,
		blockerID, nowString(), blockerID); err != nil {
		return fmt.Errorf("release dependents: %w", err)
	}
	return nil
}
