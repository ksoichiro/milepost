package store

import (
	"context"
	"database/sql"

	"github.com/ksoichiro/milepost/internal/model"
)

// RunningWork lists what a server restart would interrupt: work that runs
// inside the server process. Agent sessions are not in it: their host
// processes are detached and outlive a restart (agent sessions design, goal
// "keep agents running when the milepost server restarts"). Only a session that
// is still starting is, because its background start dies with the server. AI
// work on a runner is not in it either: the restarted server goes on with it.
// The update dialog shows the list so the owner can decide.
func (s *Store) RunningWork(ctx context.Context) ([]model.RunningWork, error) {
	out := []model.RunningWork{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		queries := []struct{ kind, sql string }{
			// A chat has no task, so the task columns are NULL and the title is
			// shown instead.
			{model.WorkAgentSession, `SELECT COALESCE(p.prefix || '-' || t.number, ''), COALESCE(t.title, a.title, '') || ' (starting)'
				FROM agent_sessions a
				LEFT JOIN tasks t ON t.id = a.task_id
				LEFT JOIN projects p ON p.id = t.project_id
				WHERE a.state = 'starting' ORDER BY a.created_at, a.id`},
			// Finish and merge jobs run in the server and fail on a restart.
			{model.WorkAgentJob, `SELECT p.prefix || '-' || t.number, j.kind
				FROM agent_jobs j JOIN tasks t ON t.id = j.task_id JOIN projects p ON p.id = t.project_id
				WHERE j.state = 'running' ORDER BY j.created_at, j.id`},
			{model.WorkRefine, `SELECT p.prefix || '-' || t.number, t.title
				FROM refinements r JOIN tasks t ON t.id = r.task_id JOIN projects p ON p.id = t.project_id
				WHERE r.state = 'running' AND ` + noRunnerWork(model.RunnerWorkRefinement, "r.id") + ` ORDER BY r.started_at, r.id`},
			{model.WorkRelationScan, `SELECT p.prefix || '-' || t.number, t.title
				FROM relation_scans r JOIN tasks t ON t.id = r.task_id JOIN projects p ON p.id = t.project_id
				WHERE r.state = 'running' AND ` + noRunnerWork(model.RunnerWorkScan, "r.id") + ` ORDER BY r.created_at, r.id`},
			{model.WorkInboxSort, `SELECT p.prefix || '-' || t.number, t.title
				FROM inbox_sorts x JOIN tasks t ON t.id = x.task_id JOIN projects p ON p.id = t.project_id
				WHERE x.state = 'running' AND ` + noRunnerWork(model.RunnerWorkSort, "x.id") + ` ORDER BY x.created_at, x.id`},
			{model.WorkRefineAnalysis, `SELECT '', p.prefix
				FROM refine_analyses r JOIN projects p ON p.id = r.project_id
				WHERE r.state = 'running' AND ` + noRunnerWork(model.RunnerWorkAnalysis, "r.id") + ` ORDER BY r.created_at, r.id`},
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
