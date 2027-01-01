package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ksoichiro/milepost/internal/model"
)

// ErrSessionTokenEnded answers a session token whose session is over, was
// launched again or belonged to a runner that was revoked.
var ErrSessionTokenEnded = errors.New("the agent session of this token has ended")

// RunnerSession is what a session token stands for.
type RunnerSession struct {
	SessionID, RunnerID string
}

// WriteTarget names the thing a request changes, to find its project.
type WriteTarget string

// The things a session token may change.
const (
	TargetProject   WriteTarget = "project"
	TargetTask      WriteTarget = "task"
	TargetComment   WriteTarget = "comment"
	TargetMilestone WriteTarget = "milestone"
)

// issueSessionTokenTx gives a session on a runner a new token and ends the
// tokens of its earlier launches.
func (s *Store) issueSessionTokenTx(tx *sql.Tx, sessionID, runnerID string) (string, error) {
	if err := s.endSessionTokensTx(tx, `session_id = ?`, sessionID); err != nil {
		return "", err
	}
	token := newRunnerSecret(model.SessionTokenPrefix)
	if _, err := tx.Exec(`INSERT INTO runner_session_tokens (token_hash, session_id, runner_id, created_at) VALUES (?, ?, ?, ?)`,
		hashSecret(token), sessionID, runnerID, formatTime(s.runnerNow())); err != nil {
		return "", fmt.Errorf("issue session token: %w", err)
	}
	return token, nil
}

// launchClaimedTx prepares the start of a session's host for the runner that
// claimed it. The new token goes into the claim only: the stored job keeps its
// payload without it. False means that the session is over.
func (s *Store) launchClaimedTx(tx *sql.Tx, job *model.RunnerClaimedJob, runnerID string) (bool, error) {
	payload := map[string]any{}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return false, fmt.Errorf("read the payload of runner job %s: %w", job.ID, err)
	}
	id, _ := payload["session_id"].(string)
	a, err := agentSessionByID(tx, id)
	if errors.Is(err, ErrNotFound) || (err == nil && a.State == model.AgentFinished) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE agent_sessions SET runner_id = ?, host_missed = 0 WHERE id = ?`, runnerID, id); err != nil {
		return false, fmt.Errorf("record the runner of a session: %w", err)
	}
	if payload["token"], err = s.issueSessionTokenTx(tx, id, runnerID); err != nil {
		return false, err
	}
	job.Payload, err = json.Marshal(payload)
	return err == nil, err
}

func (s *Store) endSessionTokensTx(tx *sql.Tx, where string, args ...any) error {
	if _, err := tx.Exec(`UPDATE runner_session_tokens SET ended_at = ? WHERE ended_at IS NULL AND `+where,
		append([]any{formatTime(s.runnerNow())}, args...)...); err != nil {
		return fmt.Errorf("end session tokens: %w", err)
	}
	return nil
}

// IssueSessionToken gives a session on a runner a new token. Only its hash is
// stored, so this is the one time it can be read.
func (s *Store) IssueSessionToken(ctx context.Context, sessionID, runnerID string) (string, error) {
	var token string
	err := s.withTx(ctx, func(tx *sql.Tx) (err error) {
		if _, err = agentSessionByID(tx, sessionID); err != nil {
			return err
		}
		if _, err = s.activeRunnerTx(tx, runnerID); err != nil {
			return err
		}
		token, err = s.issueSessionTokenTx(tx, sessionID, runnerID)
		return err
	})
	return token, err
}

// EndSessionTokens closes the API for the processes of a session on a runner.
func (s *Store) EndSessionTokens(ctx context.Context, sessionID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error { return s.endSessionTokensTx(tx, `session_id = ?`, sessionID) })
}

// RunnerSessionByToken returns the session of a token. With
// ErrSessionTokenEnded the session is returned too, so the caller can tell the
// host of that session that it is over. An unknown token is ErrNotFound.
func (s *Store) RunnerSessionByToken(ctx context.Context, token string) (RunnerSession, error) {
	var v RunnerSession
	var ended bool
	err := s.db.QueryRowContext(ctx, `SELECT t.session_id, t.runner_id, t.ended_at IS NOT NULL OR a.state = ?
		FROM runner_session_tokens t JOIN agent_sessions a ON a.id = t.session_id WHERE t.token_hash = ?`,
		string(model.AgentFinished), hashSecret(token)).Scan(&v.SessionID, &v.RunnerID, &ended)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return v, fmt.Errorf("%w: session token", ErrNotFound)
	case err != nil:
		return v, fmt.Errorf("look up session token: %w", err)
	case ended:
		return v, ErrSessionTokenEnded
	}
	return v, nil
}

// IsProjectChat reports whether the session is an Ask chat of a project. A task
// session and a help chat, which has no project, are not.
func (s *Store) IsProjectChat(ctx context.Context, sessionID string) (bool, error) {
	var is bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM agent_sessions WHERE id = ? AND kind = 'chat' AND project_id IS NOT NULL)`,
		sessionID).Scan(&is); err != nil {
		return false, fmt.Errorf("read the kind of a session: %w", err)
	}
	return is, nil
}

// IsChatAbout reports whether the session is an Ask chat about the task.
func (s *Store) IsChatAbout(ctx context.Context, sessionID, displayID string) (bool, error) {
	var is bool
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		id, err := scopedDisplayID(displayID)
		if err != nil {
			return err
		}
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM agent_sessions WHERE id = ? AND kind = 'chat' AND subject_task_id = ?)`,
			sessionID, t.ID).Scan(&is); err != nil {
			return fmt.Errorf("read the task of a chat: %w", err)
		}
		return nil
	})
	return is, err
}

// CheckRunnerWrite returns ErrForbidden unless the target belongs to a project
// that lists the runner. An id that does not exist is ErrNotFound.
func (s *Store) CheckRunnerWrite(ctx context.Context, runnerID string, target WriteTarget, id string) error {
	return s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectOfTarget(tx, target, id)
		if err != nil {
			return err
		}
		var listed bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM project_runners WHERE project_id = ? AND runner_id = ?)`, p.ID, runnerID).Scan(&listed); err != nil {
			return fmt.Errorf("check runner list: %w", err)
		}
		if !listed {
			return fmt.Errorf("%w: project %s does not list this runner", ErrForbidden, p.Prefix)
		}
		return nil
	})
}

func projectOfTarget(tx *sql.Tx, target WriteTarget, id string) (*model.Project, error) {
	switch target {
	case TargetProject:
		return projectByPrefix(tx, id)
	case TargetTask:
		display, err := scopedDisplayID(id)
		if err != nil {
			return nil, err
		}
		t, err := taskByDisplayID(tx, display)
		if err != nil {
			return nil, err
		}
		return projectByPrefix(tx, t.Prefix)
	case TargetComment:
		c, err := commentByID(tx, id)
		if err != nil {
			return nil, err
		}
		t, err := taskByID(tx, c.TaskID)
		if err != nil {
			return nil, err
		}
		return projectByPrefix(tx, t.Prefix)
	case TargetMilestone:
		m, err := milestoneByID(tx, id)
		if err != nil {
			return nil, err
		}
		return scanProject(tx.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ?`, m.ProjectID))
	}
	return nil, fmt.Errorf("%w: unknown target %q", ErrInvalid, target)
}

// RunnerPath is a project's checkout on a Remote Runner.
type RunnerPath struct {
	RunnerID, Runner, Path string
	// OriginURL is what the last check of the path found, "" when it failed.
	OriginURL string
}

// ProjectRunnerPaths are the checkouts of one project.
type ProjectRunnerPaths []RunnerPath

// Paths is the list the API shows.
func (ps ProjectRunnerPaths) Paths() []model.RunnerPath {
	out := make([]model.RunnerPath, 0, len(ps))
	for _, p := range ps {
		out = append(out, model.RunnerPath{Runner: p.Runner, RepoPath: p.Path})
	}
	return out
}

// RunnerPaths returns the checkouts on Remote Runners by project prefix.
func (s *Store) RunnerPaths(ctx context.Context) (map[string]ProjectRunnerPaths, error) {
	out := map[string]ProjectRunnerPaths{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		type row struct {
			prefix string
			RunnerPath
		}
		rows, err := queryAll(tx, `SELECT p.prefix, r.id, r.name, pr.repo_path, pr.path_check
			FROM project_runners pr JOIN projects p ON p.id = pr.project_id JOIN runners r ON r.id = pr.runner_id
			WHERE pr.runner_id <> 'local' AND pr.repo_path <> '' ORDER BY p.prefix, pr.position`,
			func(r rowScanner) (*row, error) {
				var v row
				var check string
				if err := r.Scan(&v.prefix, &v.RunnerID, &v.Runner, &v.Path, &check); err != nil {
					return nil, err
				}
				var c model.RunnerPathCheck
				if check != "" && json.Unmarshal([]byte(check), &c) == nil && c.Path == v.Path && c.Error == "" {
					v.OriginURL = c.OriginURL
				}
				return &v, nil
			})
		for _, r := range rows {
			out[r.prefix] = append(out[r.prefix], r.RunnerPath)
		}
		return err
	})
	return out, err
}
