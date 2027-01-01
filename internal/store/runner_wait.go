package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

// runnerWaitOf turns a choice into what the owner is told. A runner that is
// online has no reason.
func runnerWaitOf(c model.RunnerChoice, runners map[string]*runnerRow) *model.RunnerWait {
	r := runners[c.RunnerID]
	if r == nil {
		return &model.RunnerWait{Reason: c.Reason}
	}
	w := &model.RunnerWait{Runner: r.Name, Status: r.Status, Reason: c.Reason}
	if c.Online || w.Reason != "" {
		return w
	}
	if r.Status == model.RunnerOnline && r.Update.TakesNoJobs() {
		w.Reason = "Runner " + r.Name + " is updating"
		return w
	}
	switch r.Status {
	case model.RunnerDisabled:
		w.Reason = "Runner " + r.Name + " is disabled"
	case model.RunnerNotConnected:
		w.Reason = "Runner " + r.Name + " has not connected yet"
	case model.RunnerOffline:
		w.Reason, w.Since = "Runner "+r.Name+" is offline", r.LastSeenAt
	default:
		w.Reason = "Runner " + r.Name + " needs a newer milepost for this"
	}
	return w
}

// choiceOfTx is chooseRunner for one runner, or for the list of the project
// when pinnedID is empty.
func choiceOfTx(tx *sql.Tx, runners map[string]*runnerRow, projectID, pinnedID, tool string, needsPath bool, minProtocol int) (model.RunnerChoice, error) {
	// A pinned job names its path itself.
	list, of := []projectRunnerRow{{runnerID: pinnedID, path: "-"}}, "this job"
	if pinnedID == "" {
		var err error
		of = runnerListOwner(projectID)
		if list, err = runnerListTx(tx, projectID); err != nil {
			return model.RunnerChoice{}, err
		}
	}
	return chooseRunner(list, runners, tool, needsPath, minProtocol, of), nil
}

// jobChoiceTx says where the waiting job j would run now.
func jobChoiceTx(tx *sql.Tx, runners map[string]*runnerRow, j *runnerJobRow) (model.RunnerChoice, error) {
	if j.kind != model.RunnerJobRepoCreate || j.pinnedID != "" {
		return choiceOfTx(tx, runners, j.projectID, j.pinnedID, j.tool, j.needsPath, j.minProtocol())
	}
	list, err := repoCreateListTx(tx)
	if err != nil {
		return model.RunnerChoice{}, err
	}
	if len(list) == 0 {
		return model.RunnerChoice{Queued: true, Reason: "The default list no longer has a runner on another machine"}, nil
	}
	return chooseRunner(list, runners, j.tool, j.needsPath, j.minProtocol(), runnerListOwner("")), nil
}

// RunnerWait says why no runner would take a job of the kind now, or nil when
// one would. An empty tool means the tool of the kind.
func (s *Store) RunnerWait(ctx context.Context, projectID, pinnedID, tool, kind string) (*model.RunnerWait, error) {
	k, ok := model.RunnerJobKinds[kind]
	if !ok {
		return nil, fmt.Errorf("%w: unknown runner job kind %q", ErrInvalid, kind)
	}
	var out *model.RunnerWait
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		c, err := choiceOfTx(tx, runners, projectID, pinnedID, cmp.Or(tool, k.Tool), k.NeedsPath, k.MinProtocol)
		if err == nil && !c.Online {
			out = runnerWaitOf(c, runners)
		}
		return err
	})
	return out, err
}

// ChooseNamedRunner is ChooseRunner for a runner of the project's list the
// owner named. One that is offline is chosen too. One that could never do it
// is ErrInvalid.
func (s *Store) ChooseNamedRunner(ctx context.Context, projectID, name, tool, kind string) (model.RunnerChoice, error) {
	var out model.RunnerChoice
	k, ok := model.RunnerJobKinds[kind]
	if !ok {
		return out, fmt.Errorf("%w: unknown runner job kind %q", ErrInvalid, kind)
	}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		list, err := projectRunnersTx(tx, projectID)
		if err != nil {
			return fmt.Errorf("list project runners: %w", err)
		}
		if len(list) == 0 && name == model.LocalRunnerID {
			out = model.RunnerChoice{RunnerID: model.LocalRunnerID, Name: name, Online: true}
			return nil
		}
		for _, e := range list {
			r := runners[e.runnerID]
			if r == nil || r.RevokedAt != nil || !strings.EqualFold(r.Name, name) {
				continue
			}
			if k.NeedsPath && e.path == "" {
				return fmt.Errorf("%w: runner %s has no path to the repository", ErrInvalid, r.Name)
			}
			if out = chooseRunner([]projectRunnerRow{e}, runners, tool, k.NeedsPath, k.MinProtocol, "this project"); out.RunnerID == "" {
				return fmt.Errorf("%w: runner %s has no %s", ErrInvalid, r.Name, tool)
			}
			return nil
		}
		return fmt.Errorf("%w: runner %s is not in the runner list of this project", ErrInvalid, name)
	})
	return out, err
}

// RunnerByID returns a runner, revoked ones included.
func (s *Store) RunnerByID(ctx context.Context, id string) (*model.Runner, error) {
	var out *model.Runner
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		r, err := scanRunner(tx.QueryRow(`SELECT `+runnerCols+` FROM runners WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read runner: %w", err)
		}
		s.fillStatus(r)
		out = &r.Runner
		return nil
	})
	return out, err
}

// Starts of the keys of jobs that belong to a task. The packages that make the
// jobs choose the rest of the key.
const (
	startJobKey      = "agent/start-"
	finishJobKey     = "agent/finish-"
	refinementJobKey = model.RunnerWorkRefinement + "/"
)

// describeJobTx adds what the job is for and what it waits for.
func (s *Store) describeJobTx(tx *sql.Tx, runners map[string]*runnerRow, j *runnerJobRow, out *model.RunnerJob) error {
	query, id := "", ""
	if rest, ok := strings.CutPrefix(j.key, finishJobKey); ok {
		id, _, _ = strings.Cut(rest, "/")
		query = `SELECT p.prefix, t.number, COALESCE(json_extract(a.request, '$.session_id'), '') FROM agent_jobs a JOIN tasks t ON t.id = a.task_id JOIN projects p ON p.id = t.project_id WHERE a.id = ?`
	} else if rest, ok := strings.CutPrefix(j.key, refinementJobKey); ok {
		id, _, _ = strings.Cut(rest, "/")
		query = `SELECT p.prefix, t.number, '' FROM refinements r JOIN tasks t ON t.id = r.task_id JOIN projects p ON p.id = t.project_id WHERE r.id = ?`
	} else {
		if rest, ok := strings.CutPrefix(j.key, startJobKey); ok {
			id, _, _ = strings.Cut(rest, "/")
		} else if err := tx.QueryRow(`SELECT CASE WHEN json_valid(payload) THEN COALESCE(json_extract(payload, '$.session_id'), '') ELSE '' END FROM runner_jobs WHERE id = ?`, j.id).Scan(&id); err != nil {
			return fmt.Errorf("read the session of a runner job: %w", err)
		}
		query = `SELECT p.prefix, t.number, a.id FROM agent_sessions a JOIN tasks t ON t.id = COALESCE(a.task_id, a.subject_task_id) JOIN projects p ON p.id = t.project_id WHERE a.id = ?`
	}
	if id != "" {
		var d model.DisplayID
		err := tx.QueryRow(query, id).Scan(&d.Prefix, &d.Number, &out.SessionID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("find the task of a runner job: %w", err)
		}
		if err == nil {
			out.DisplayID = d.String()
		}
	}
	if j.state != model.RunnerJobWaiting {
		return nil
	}
	c, err := jobChoiceTx(tx, runners, j)
	if err != nil {
		return err
	}
	out.Wait = runnerWaitOf(c, runners)
	return nil
}

// refinementWaitTx returns what a refinement waits for, or nil when none of its
// calls is in the queue.
func (s *Store) refinementWaitTx(tx *sql.Tx, runners map[string]*runnerRow, refinementID string) (*model.RunnerWait, error) {
	j, err := scanRunnerJobRow(tx.QueryRow(`SELECT `+runnerJobCols+` FROM runner_jobs WHERE state = 'waiting' AND key >= ? AND key < ? ORDER BY created_at LIMIT 1`,
		refinementJobKey+refinementID+"/", refinementJobKey+refinementID+"0"))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the waiting job of a refinement: %w", err)
	}
	c, err := jobChoiceTx(tx, runners, j)
	if err != nil {
		return nil, err
	}
	return runnerWaitOf(c, runners), nil
}

// runnerSessionsTx returns the live sessions by the ID of their runner. One
// whose start waits for a runner is on none.
func runnerSessionsTx(tx *sql.Tx) (map[string][]model.RunnerSession, error) {
	rows, err := tx.Query(`SELECT a.runner_id, a.id, a.kind, a.state, COALESCE(t.title, a.title), COALESCE(t.number, 0), COALESCE(tp.prefix, p.prefix, '')
		FROM agent_sessions a
		LEFT JOIN tasks t ON t.id = COALESCE(a.task_id, a.subject_task_id)
		LEFT JOIN projects tp ON tp.id = t.project_id
		LEFT JOIN projects p ON p.id = a.project_id
		WHERE a.runner_id <> '' AND a.state IN ('starting', 'running', 'requires_action', 'idle')
		ORDER BY a.created_at, a.id`)
	if err != nil {
		return nil, fmt.Errorf("list the sessions of runners: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]model.RunnerSession{}
	for rows.Next() {
		var v model.RunnerSession
		var runnerID string
		var number int64
		if err := rows.Scan(&runnerID, &v.SessionID, &v.Kind, &v.State, &v.Title, &number, &v.ProjectPrefix); err != nil {
			return nil, err
		}
		if number > 0 {
			v.DisplayID = model.DisplayID{Prefix: v.ProjectPrefix, Number: number}.String()
		}
		out[runnerID] = append(out[runnerID], v)
	}
	return out, rows.Err()
}
