package store

import (
	"context"
	"database/sql"

	"github.com/ksoichiro/fuda/internal/model"
)

// RunningWork lists what a server restart would interrupt: agent sessions that
// are not finished, and the Refine runs, relation scans and Refine analyses
// that are still running. The update dialog shows it so the owner can decide.
func (s *Store) RunningWork(ctx context.Context) ([]model.RunningWork, error) {
	out := []model.RunningWork{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		queries := []struct{ kind, sql string }{
			// A chat has no task, so the task columns are NULL and the title is
			// shown instead.
			{model.WorkAgentSession, `SELECT COALESCE(p.prefix || '-' || t.number, ''), COALESCE(t.title, a.title, '') || ' (' || a.state || ')'
				FROM agent_sessions a
				LEFT JOIN tasks t ON t.id = a.task_id
				LEFT JOIN projects p ON p.id = t.project_id
				WHERE a.state IN ` + liveStates + ` ORDER BY a.created_at, a.id`},
			{model.WorkRefine, `SELECT p.prefix || '-' || t.number, t.title
				FROM refinements r JOIN tasks t ON t.id = r.task_id JOIN projects p ON p.id = t.project_id
				WHERE r.state = 'running' ORDER BY r.started_at, r.id`},
			{model.WorkRelationScan, `SELECT p.prefix || '-' || t.number, t.title
				FROM relation_scans r JOIN tasks t ON t.id = r.task_id JOIN projects p ON p.id = t.project_id
				WHERE r.state = 'running' ORDER BY r.created_at, r.id`},
			{model.WorkRefineAnalysis, `SELECT '', p.prefix
				FROM refine_analyses r JOIN projects p ON p.id = r.project_id
				WHERE r.state = 'running' ORDER BY r.created_at, r.id`},
		}
		for _, q := range queries {
			rows, err := tx.Query(q.sql)
			if err != nil {
				return err
			}
			for rows.Next() {
				w := model.RunningWork{Kind: q.kind}
				if err := rows.Scan(&w.TaskID, &w.Detail); err != nil {
					_ = rows.Close()
					return err
				}
				out = append(out, w)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
		}
		return nil
	})
	return out, err
}
