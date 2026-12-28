package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	agentJobCols = `j.id, j.task_id, p.prefix || '-' || t.number, j.kind, j.state, j.actor, j.request, j.result,
		j.created_at, j.finished_at, j.plan`
	agentJobFrom   = ` FROM agent_jobs j JOIN tasks t ON t.id = j.task_id JOIN projects p ON p.id = t.project_id`
	defaultJobList = 50
)

type agentJobRequest struct {
	Merge  []string `json:"merge"`
	Status string   `json:"status"`
	// SessionID is the session of a start job.
	SessionID string `json:"session_id"`
}

type agentJobResult struct {
	Merged        []string `json:"merged"`
	KeptWorktrees []string `json:"kept_worktrees"`
	Error         string   `json:"error"`
}

// nonNil keeps list fields as [] rather than null in JSON.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func scanAgentJob(r rowScanner) (*model.AgentJob, error) {
	var j model.AgentJob
	var req, res, created, plan string
	var finished sql.NullString
	if err := r.Scan(&j.ID, &j.TaskID, &j.DisplayID, &j.Kind, &j.State, &j.Actor, &req, &res, &created, &finished, &plan); err != nil {
		return nil, err
	}
	var rq agentJobRequest
	if err := json.Unmarshal([]byte(req), &rq); err != nil {
		return nil, fmt.Errorf("decode agent job request: %w", err)
	}
	var rs agentJobResult
	if err := json.Unmarshal([]byte(res), &rs); err != nil {
		return nil, fmt.Errorf("decode agent job result: %w", err)
	}
	j.Merge, j.Status, j.SessionID = nonNil(rq.Merge), rq.Status, rq.SessionID
	j.Merged, j.KeptWorktrees, j.Error = nonNil(rs.Merged), nonNil(rs.KeptWorktrees), rs.Error
	if plan != "" {
		j.Plan = json.RawMessage(plan)
	}
	var err error
	if j.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if finished.Valid {
		t, err := parseTime(finished.String)
		if err != nil {
			return nil, err
		}
		j.FinishedAt = &t
	}
	return &j, nil
}

func agentJobByID(tx *sql.Tx, id string) (*model.AgentJob, error) {
	j, err := scanAgentJob(tx.QueryRow(`SELECT `+agentJobCols+agentJobFrom+` WHERE j.id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "agent job "+id)
	}
	return j, nil
}

// CreateAgentJob records a job in the running state.
func (s *Store) CreateAgentJob(ctx context.Context, actor string, id model.DisplayID, kind string, merge []string, status string) (*model.AgentJob, error) {
	return s.createAgentJob(ctx, actor, id, kind, agentJobRequest{Merge: nonNil(merge), Status: status})
}

// CreateStartJob records a running job that brings up the session.
func (s *Store) CreateStartJob(ctx context.Context, actor string, id model.DisplayID, sessionID string) (*model.AgentJob, error) {
	return s.createAgentJob(ctx, actor, id, model.AgentJobStart, agentJobRequest{Merge: []string{}, SessionID: sessionID})
}

func (s *Store) createAgentJob(ctx context.Context, actor string, id model.DisplayID, kind string, rq agentJobRequest) (*model.AgentJob, error) {
	var out *model.AgentJob
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		req, err := json.Marshal(rq)
		if err != nil {
			return err
		}
		jid := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO agent_jobs (id, task_id, kind, state, actor, request, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			jid, t.ID, kind, model.AgentJobRunning, actor, string(req), nowString()); err != nil {
			return fmt.Errorf("insert agent job: %w", err)
		}
		out, err = agentJobByID(tx, jid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CompleteAgentJob finishes a running job. An empty jobErr means it succeeded.
// A job that already finished is an ErrConflict.
func (s *Store) CompleteAgentJob(ctx context.Context, jobID string, merged, kept []string, jobErr string) (*model.AgentJob, error) {
	var out *model.AgentJob
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		cur, err := agentJobByID(tx, jobID)
		if err != nil {
			return err
		}
		if cur.State != model.AgentJobRunning {
			return fmt.Errorf("%w: agent job %s already %s", ErrConflict, jobID, cur.State)
		}
		res, err := json.Marshal(agentJobResult{Merged: nonNil(merged), KeptWorktrees: nonNil(kept), Error: jobErr})
		if err != nil {
			return err
		}
		state := model.AgentJobSucceeded
		if jobErr != "" {
			state = model.AgentJobFailed
		}
		if _, err := tx.Exec(`UPDATE agent_jobs SET state = ?, result = ?, finished_at = ? WHERE id = ?`,
			state, string(res), nowString(), jobID); err != nil {
			return err
		}
		out, err = agentJobByID(tx, jobID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetAgentJob returns one job.
func (s *Store) GetAgentJob(ctx context.Context, jobID string) (*model.AgentJob, error) {
	var out *model.AgentJob
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = agentJobByID(tx, jobID)
		return err
	})
	return out, err
}

// ListAgentJobs returns jobs newest first. A Task that does not exist is an
// ErrNotFound.
func (s *Store) ListAgentJobs(ctx context.Context, f model.AgentJobFilter) ([]model.AgentJob, error) {
	out := []model.AgentJob{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		where, args := ` WHERE 1 = 1`, []any{}
		if f.Task != nil {
			t, err := taskByDisplayID(tx, *f.Task)
			if err != nil {
				return err
			}
			where += ` AND j.task_id = ?`
			args = append(args, t.ID)
		}
		if f.State != "" {
			where += ` AND j.state = ?`
			args = append(args, f.State)
		}
		limit := f.Limit
		if limit <= 0 {
			limit = defaultJobList
		}
		rows, err := tx.Query(`SELECT `+agentJobCols+agentJobFrom+where+` ORDER BY j.created_at DESC, j.id DESC LIMIT ?`,
			append(args, limit)...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			j, err := scanAgentJob(rows)
			if err != nil {
				return err
			}
			out = append(out, *j)
		}
		return rows.Err()
	})
	return out, err
}

// FailRunningAgentJobs marks every running job failed with reason, for jobs
// whose worker died with the server. A job with a plan goes on instead. It
// returns how many changed.
func (s *Store) FailRunningAgentJobs(ctx context.Context, reason string) (int, error) {
	var n int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := json.Marshal(agentJobResult{Merged: []string{}, KeptWorktrees: []string{}, Error: reason})
		if err != nil {
			return err
		}
		r, err := tx.Exec(`UPDATE agent_jobs SET state = ?, result = ?, finished_at = ? WHERE state = ? AND plan = ''`,
			model.AgentJobFailed, string(res), nowString(), model.AgentJobRunning)
		if err != nil {
			return err
		}
		c, err := r.RowsAffected()
		n = int(c)
		return err
	})
	return n, err
}

// SaveAgentJobPlan stores what the owner of a running job needs to go on with
// it after a restart of the server.
func (s *Store) SaveAgentJobPlan(ctx context.Context, jobID string, plan any) error {
	b, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("encode agent job plan: %w", err)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		r, err := tx.Exec(`UPDATE agent_jobs SET plan = ? WHERE id = ? AND state = ?`, string(b), jobID, model.AgentJobRunning)
		if err != nil {
			return fmt.Errorf("save agent job plan: %w", err)
		}
		if n, err := r.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return fmt.Errorf("%w: no running agent job %s", ErrConflict, jobID)
	})
}

// PlannedAgentJobs returns the running jobs that have a plan, the oldest first.
func (s *Store) PlannedAgentJobs(ctx context.Context) ([]model.AgentJob, error) {
	var out []model.AgentJob
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = queryAll(tx, `SELECT `+agentJobCols+agentJobFrom+` WHERE j.state = ? AND j.plan <> '' ORDER BY j.created_at, j.id`,
			scanAgentJob, model.AgentJobRunning)
		return err
	})
	return out, err
}
