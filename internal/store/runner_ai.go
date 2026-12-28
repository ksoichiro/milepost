package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// awaitRunnerPoll is how often a waiting job is looked at when nothing woke
// the queue.
const awaitRunnerPoll = 30 * time.Second

// potentialRunner reports whether the runner could run a job once it is back.
// One that has never connected has reported no tools yet.
func potentialRunner(r *runnerRow, tool string) bool {
	return r != nil && r.RevokedAt == nil && (len(r.Capabilities.Tools) == 0 || r.Capabilities.Has(tool))
}

// readyRunner reports whether the runner would take the job now.
func readyRunner(r *runnerRow, tool string, minProtocol int) bool {
	return r != nil && r.Online && r.Protocol >= minProtocol && canTake(r, tool)
}

// chooseRunner returns the runner of the list a job goes to: the first that is
// ready, or the first that could run it later.
func chooseRunner(list []projectRunnerRow, runners map[string]*runnerRow, tool string, needsPath bool, minProtocol int, of string) model.RunnerChoice {
	out := model.RunnerChoice{Queued: true}
	paths, active := 0, 0
	for _, e := range list {
		r := runners[e.runnerID]
		if r == nil || r.RevokedAt != nil {
			continue
		}
		active++
		if needsPath && e.path == "" {
			continue
		}
		paths++
		if readyRunner(r, tool, minProtocol) {
			out.RunnerID, out.Name, out.RepoPath, out.Online = r.ID, r.Name, e.path, true
			return out
		}
		if out.RunnerID == "" && potentialRunner(r, tool) {
			out.RunnerID, out.Name, out.RepoPath = r.ID, r.Name, e.path
		}
	}
	switch {
	case out.RunnerID != "":
	case active == 0:
		out.Reason = "Every runner of " + of + " was revoked"
	case paths == 0:
		out.Reason = "No runner of " + of + " has a path to the repository"
	default:
		out.Reason = "No runner of " + of + " has " + tool
	}
	return out
}

func runnerListOwner(projectID string) string {
	if projectID == "" {
		return "the default list"
	}
	return "this project"
}

// chooseRunnerTx looks at the list the owner set. Without one the choice is
// not queued.
func (s *Store) chooseRunnerTx(tx *sql.Tx, runners map[string]*runnerRow, projectID, tool, kind string) (model.RunnerChoice, error) {
	k, ok := model.RunnerJobKinds[kind]
	if !ok {
		return model.RunnerChoice{}, fmt.Errorf("%w: unknown runner job kind %q", ErrInvalid, kind)
	}
	var set int
	var err error
	if projectID == "" {
		var ids []string
		ids, err = defaultRunnerIDsTx(tx)
		set = len(ids)
	} else {
		err = tx.QueryRow(`SELECT COUNT(*) FROM project_runners WHERE project_id = ?`, projectID).Scan(&set)
	}
	if err != nil {
		return model.RunnerChoice{}, fmt.Errorf("read the runner list: %w", err)
	}
	if set == 0 {
		return model.RunnerChoice{RunnerID: model.LocalRunnerID, Name: model.LocalRunnerID, Online: true}, nil
	}
	list, err := runnerListTx(tx, projectID)
	if err != nil {
		return model.RunnerChoice{}, err
	}
	return chooseRunner(list, runners, tool, k.NeedsPath, k.MinProtocol, runnerListOwner(projectID)), nil
}

// ChooseRunner says where a job of the kind would run now: by the project's
// runner list, or by the default list when projectID is empty.
func (s *Store) ChooseRunner(ctx context.Context, projectID, tool, kind string) (model.RunnerChoice, error) {
	var out model.RunnerChoice
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		out, err = s.chooseRunnerTx(tx, runners, projectID, tool, kind)
		return err
	})
	return out, err
}

// RemoteRunnerListed reports whether a project or the default list names a
// Remote Runner that may take work.
func (s *Store) RemoteRunnerListed(ctx context.Context) (bool, error) {
	found := false
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		ids, err := defaultRunnerIDsTx(tx)
		if err != nil {
			return err
		}
		listed, err := queryAll(tx, `SELECT DISTINCT runner_id FROM project_runners`, func(r rowScanner) (*string, error) {
			var id string
			return &id, r.Scan(&id)
		})
		if err != nil {
			return fmt.Errorf("list the runners of projects: %w", err)
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		for _, id := range append(ids, listed...) {
			r := runners[id]
			if r != nil && id != model.LocalRunnerID && r.RevokedAt == nil && r.Status != model.RunnerDisabled {
				found = true
			}
		}
		return nil
	})
	return found, err
}

// RunnerUnavailable says why no runner would take a job of the kind now, or
// "" when one would. pinnedID names the only runner that may run it.
func (s *Store) RunnerUnavailable(ctx context.Context, projectID, pinnedID, kind string) (string, error) {
	k, ok := model.RunnerJobKinds[kind]
	if !ok {
		return "", fmt.Errorf("%w: unknown runner job kind %q", ErrInvalid, kind)
	}
	var reason string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		// A pinned job names its path itself.
		list, of := []projectRunnerRow{{runnerID: pinnedID, path: "-"}}, "this job"
		if pinnedID == "" {
			of = runnerListOwner(projectID)
			if list, err = runnerListTx(tx, projectID); err != nil {
				return err
			}
		}
		c := chooseRunner(list, runners, k.Tool, k.NeedsPath, k.MinProtocol, of)
		if c.Online {
			return nil
		}
		if reason = c.Reason; reason != "" {
			return nil
		}
		r := runners[c.RunnerID]
		switch r.Status {
		case model.RunnerDisabled:
			reason = "Runner " + r.Name + " is disabled"
		case model.RunnerNotConnected:
			reason = "Runner " + r.Name + " has not connected yet"
		case model.RunnerOffline:
			reason = "Runner " + r.Name + " is offline"
		default:
			reason = "Runner " + r.Name + " needs a newer milepost for this"
		}
		return nil
	})
	return reason, err
}

// AwaitRunnerJob waits until the job has ended and returns it with its result.
// It calls onChange with the job at first and at each change of its state or
// claim. A waiting job that no runner of its list could ever run fails with
// the reason.
func (s *Store) AwaitRunnerJob(ctx context.Context, id string, onChange func(*model.RunnerJob)) (*model.RunnerJob, error) {
	poll := time.NewTicker(awaitRunnerPoll)
	defer poll.Stop()
	last := ""
	for {
		wake := s.runnerWake()
		if err := s.failStrandedRunnerJob(ctx, id); err != nil {
			return nil, err
		}
		j, err := s.GetRunnerJob(ctx, id)
		if err != nil {
			return nil, err
		}
		if now := fmt.Sprintf("%s/%d", j.State, j.Claims); now != last {
			last = now
			if onChange != nil {
				onChange(j)
			}
		}
		if j.Final() {
			return j, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-poll.C:
		case <-wake:
		}
	}
}

// strandedTx returns why nobody is left to run a waiting job, or "".
func (s *Store) strandedTx(tx *sql.Tx, id string) (*runnerJobRow, string, error) {
	j, err := runnerJobTx(tx, id)
	if err != nil || j.state != model.RunnerJobWaiting {
		return nil, "", err
	}
	runners, err := s.runnersTx(tx)
	if err != nil {
		return nil, "", err
	}
	// A pinned job names its path itself.
	list, of := []projectRunnerRow{{runnerID: j.pinnedID, path: "-"}}, "this job"
	if j.pinnedID == "" {
		of = runnerListOwner(j.projectID)
		if list, err = runnerListTx(tx, j.projectID); err != nil {
			return nil, "", err
		}
	}
	return j, chooseRunner(list, runners, j.tool, j.needsPath, j.minProtocol(), of).Reason, nil
}

// failStrandedRunnerJob ends a waiting job that nobody is left to run, for
// example because its runners were revoked or taken off the list.
func (s *Store) failStrandedRunnerJob(ctx context.Context, id string) error {
	var reason string
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		_, reason, err = s.strandedTx(tx, id)
		return err
	})
	if err != nil || reason == "" {
		return err
	}
	return s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		j, reason, err := s.strandedTx(tx, id)
		if err != nil || reason == "" {
			return err
		}
		return s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, reason)
	})
}

// SaveRunnerWork stores what a restarted server needs to go on with a piece of
// work, or replaces it.
func (s *Store) SaveRunnerWork(ctx context.Context, w model.RunnerWork) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO runner_work (key, state, created_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET state = excluded.state`, w.Key, string(w.State), formatTime(s.runnerNow())); err != nil {
			return fmt.Errorf("save runner work: %w", err)
		}
		return nil
	})
}

// runnerWorkTables names the table of the records each kind of work is about.
var runnerWorkTables = map[string]string{
	model.RunnerWorkRefinement: "refinements",
	model.RunnerWorkAnalysis:   "refine_analyses",
	model.RunnerWorkScan:       "relation_scans",
	model.RunnerWorkSearch:     "ai_searches",
	model.RunnerWorkSort:       "inbox_sorts",
}

// RunnerWorks returns the work that was not final, oldest first.
func (s *Store) RunnerWorks(ctx context.Context) ([]model.RunnerWork, error) {
	var out []model.RunnerWork
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = queryAll(tx, `SELECT key, state FROM runner_work ORDER BY created_at, key`, func(r rowScanner) (*model.RunnerWork, error) {
			var w model.RunnerWork
			var state string
			err := r.Scan(&w.Key, &state)
			w.State = json.RawMessage(state)
			return &w, err
		})
		if err != nil {
			return err
		}
		for i := range out {
			w := &out[i]
			kind, id, _ := strings.Cut(w.Key, "/")
			table, ok := runnerWorkTables[kind]
			if !ok {
				continue
			}
			// No row: the task was deleted.
			err := tx.QueryRow(`SELECT state = 'running', backend FROM `+table+` WHERE id = ?`, id).Scan(&w.Running, &w.Backend)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list runner work: %w", err)
	}
	return out, nil
}

// FinishRunnerWork forgets a piece of work that is final. Its jobs are
// released, which cancels those that have not ended.
func (s *Store) FinishRunnerWork(ctx context.Context, key string) error {
	return s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		if err := s.releaseRunnerJobsTx(tx, key+"/"); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM runner_work WHERE key = ?`, key); err != nil {
			return fmt.Errorf("forget runner work: %w", err)
		}
		return nil
	})
}

// noRunnerWork is the condition that a row's work does not go on after a
// restart. The column is the ID of the row, with its table.
func noRunnerWork(kind, column string) string {
	return `NOT EXISTS (SELECT 1 FROM runner_work WHERE key = '` + kind + `/' || ` + column + `)`
}

// RunnerJobImageTask returns the task whose image a runner may read for its
// current claim. The job has to show that image.
func (s *Store) RunnerJobImageTask(ctx context.Context, runnerID, jobID, token, imageID string) (taskID string, err error) {
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.heldRunnerJobTx(tx, runnerID, jobID, token); err != nil {
			return err
		}
		var raw string
		if err := tx.QueryRow(`SELECT payload FROM runner_jobs WHERE id = ?`, jobID).Scan(&raw); err != nil {
			return fmt.Errorf("read runner job payload: %w", err)
		}
		var p model.RunnerAIPayload
		// A job of another kind has no payload of this form, or no images.
		if json.Unmarshal([]byte(raw), &p) != nil || p.Context == nil || !slices.Contains(p.Context.AttachedIDs, imageID) {
			return fmt.Errorf("%w: image %s of runner job %s", ErrNotFound, imageID, jobID)
		}
		taskID = p.Context.TaskID
		return nil
	})
	return taskID, err
}

// heldRunnerJobTx returns the job a runner's current claim is for.
func (s *Store) heldRunnerJobTx(tx *sql.Tx, runnerID, jobID, token string) (*runnerJobRow, error) {
	if _, err := s.activeRunnerTx(tx, runnerID); err != nil {
		return nil, err
	}
	j, err := runnerJobTx(tx, jobID)
	if err != nil {
		return nil, err
	}
	if j.state != model.RunnerJobRunning || !j.heldBy(runnerID, token) {
		return nil, errStaleClaim
	}
	return j, nil
}

// recordUsageTx keeps the plan usage a runner read as that runner's own.
func (s *Store) recordUsageTx(tx *sql.Tx, j *runnerJobRow, result json.RawMessage) error {
	var info map[string]json.RawMessage
	if json.Unmarshal(result, &info) != nil || len(info) == 0 {
		return nil
	}
	return storeRateLimitTx(tx, j.pinnedID, j.tool, result, s.runnerNow())
}

func storeRateLimitTx(tx *sql.Tx, runnerID, backend string, info json.RawMessage, at time.Time) error {
	_, err := tx.Exec(`INSERT INTO agent_rate_limit_snapshots (runner_id, backend, rate_limit, received_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (runner_id, backend) DO UPDATE SET rate_limit = excluded.rate_limit, received_at = excluded.received_at`,
		runnerID, backend, string(info), formatTime(at))
	return err
}

// refineRepoTx reports whether refine can read a repository of the project:
// on a listed runner that has a path, or in the project's repo_path when none
// is listed. here says whether the project is about to have such a path.
func refineRepoTx(tx *sql.Tx, projectID string, here bool) (bool, error) {
	list, err := projectRunnersTx(tx, projectID)
	if err != nil {
		return false, fmt.Errorf("list project runners: %w", err)
	}
	if len(list) == 0 {
		return here, nil
	}
	return slices.ContainsFunc(list, func(e projectRunnerRow) bool {
		if e.runnerID == model.LocalRunnerID {
			return here
		}
		return e.path != ""
	}), nil
}

// autoRefineProjectsTx returns the IDs of the projects whose automatic refine
// could run now. Tasks of the others wait without taking a place.
func (s *Store) autoRefineProjectsTx(tx *sql.Tx) ([]string, error) {
	type project struct{ id, path string }
	projects, err := queryAll(tx, `SELECT id, COALESCE(repo_path, '') FROM projects WHERE refine_auto_start = 1 AND archived_at IS NULL`,
		func(r rowScanner) (*project, error) { var p project; return &p, r.Scan(&p.id, &p.path) })
	if err != nil {
		return nil, err
	}
	runners, err := s.runnersTx(tx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, p := range projects {
		for _, tool := range []string{model.RefineBackendClaude, model.RefineBackendCodex} {
			c, err := s.chooseRunnerTx(tx, runners, p.id, tool, model.RunnerJobAIRefine)
			if err != nil {
				return nil, err
			}
			if (c.Queued && c.Online) || (!c.Queued && p.path != "") {
				out = append(out, p.id)
				break
			}
		}
	}
	return out, nil
}
