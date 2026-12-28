package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// AddRunnerCleanup records a worktree that is to be removed once its runner is
// back. A worktree that is already recorded is not recorded twice.
func (s *Store) AddRunnerCleanup(ctx context.Context, c model.RunnerCleanup) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO runner_cleanups
			(id, runner_id, project_id, session_id, repo_path, worktree_path, branch, step, target, reason, created_at)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM runner_cleanups WHERE runner_id = ? AND worktree_path = ? AND closed_at IS NULL)`,
			ulid.Make().String(), c.RunnerID, c.ProjectID, c.SessionID, c.RepoPath, c.WorktreePath, c.Branch, c.Step, c.Target,
			c.Reason, nowString(), c.RunnerID, c.WorktreePath)
		if err != nil {
			return fmt.Errorf("add runner cleanup: %w", err)
		}
		return nil
	})
}

// OpenRunnerCleanups returns the worktrees that are still to be removed, the
// oldest first.
func (s *Store) OpenRunnerCleanups(ctx context.Context) ([]model.RunnerCleanup, error) {
	var out []model.RunnerCleanup
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = queryAll(tx, `SELECT id, runner_id, project_id, session_id, repo_path, worktree_path, branch, step, target, reason
			FROM runner_cleanups WHERE closed_at IS NULL ORDER BY created_at, id`,
			func(r rowScanner) (*model.RunnerCleanup, error) {
				var c model.RunnerCleanup
				return &c, r.Scan(&c.ID, &c.RunnerID, &c.ProjectID, &c.SessionID, &c.RepoPath, &c.WorktreePath, &c.Branch,
					&c.Step, &c.Target, &c.Reason)
			})
		return err
	})
	return out, err
}

// CloseRunnerCleanup ends a cleanup. note says why the worktree stays, and is
// empty when it was removed.
func (s *Store) CloseRunnerCleanup(ctx context.Context, id, note string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE runner_cleanups SET closed_at = ?, note = ? WHERE id = ? AND closed_at IS NULL`, nowString(), note, id)
		return err
	})
}
