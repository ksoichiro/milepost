package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ksoichiro/milepost/internal/model"
)

// workingByRunnerTx counts the task sessions in starting or running per runner
// ID, the ones WorkingAgentSessions counts for all machines together. One that
// waits for a runner counts on the runner it is expected on.
func workingByRunnerTx(tx *sql.Tx) (map[string]int, error) {
	rows, err := tx.Query(`SELECT COALESCE(NULLIF(runner_id, ''), planned_runner_id), COUNT(*) FROM agent_sessions
		WHERE kind = 'task' AND state IN ('starting', 'running') GROUP BY 1`)
	if err != nil {
		return nil, fmt.Errorf("count working sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func runnerSlotsTx(tx *sql.Tx) (map[string]model.RunnerSlots, error) {
	working, err := workingByRunnerTx(tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT id, name, max_sessions FROM runners WHERE revoked_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("read runner limits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]model.RunnerSlots{}
	for rows.Next() {
		var id string
		var r model.RunnerSlots
		if err := rows.Scan(&id, &r.Name, &r.Max); err != nil {
			return nil, err
		}
		r.Working = working[id]
		out[id] = r
	}
	return out, rows.Err()
}

// RunnerSlots returns the working sessions and the limit of every runner that
// is not revoked, by ID.
func (s *Store) RunnerSlots(ctx context.Context) (map[string]model.RunnerSlots, error) {
	var out map[string]model.RunnerSlots
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = runnerSlotsTx(tx)
		return err
	})
	return out, err
}

// checkRunnerSlotTx returns ErrRunnerFull when no further session may work on a
// runner. An unknown runner has no limit.
func checkRunnerSlotTx(tx *sql.Tx, runnerID string) error {
	slots, err := runnerSlotsTx(tx)
	if err != nil {
		return err
	}
	if r := slots[runnerID]; r.Full() {
		return fmt.Errorf("%w: %d of %d sessions are working on %s", ErrRunnerFull, r.Working, r.Max, r.Name)
	}
	return nil
}
