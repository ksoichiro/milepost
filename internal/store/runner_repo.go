package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// repoCreatePayload is what a runner is asked for, with who asked. A runner
// ignores the actor.
type repoCreatePayload struct {
	model.RepoCreate
	Actor string `json:"actor"`
}

// repoCreateReply is how a runner answers its git operations (remoteReply of
// the agent package): git's refusal is an answer too, not a failed job.
type repoCreateReply struct {
	Output string `json:"output"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// repoOwner names the repository a project wants. It is the same for each try,
// so a try after a lost answer finds what the first one made.
func repoOwner(projectID, cloneURL string) string {
	sum := sha256.Sum256([]byte(cloneURL))
	return "repo-" + projectID + "-" + hex.EncodeToString(sum[:6])
}

// runnerPathTx returns the first path of the project on a Remote Runner as
// "name: path", or "".
func runnerPathTx(tx *sql.Tx, projectID string) (string, error) {
	var out string
	err := tx.QueryRow(`SELECT r.name || ': ' || pr.repo_path FROM project_runners pr JOIN runners r ON r.id = pr.runner_id
		WHERE pr.project_id = ? AND pr.runner_id <> 'local' AND pr.repo_path <> '' ORDER BY pr.position LIMIT 1`, projectID).Scan(&out)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read the runner paths of a project: %w", err)
	}
	return out, nil
}

// checkNoRepositoryTx refuses a project that has a repository, on the server or
// on a runner, and the inbox, which cannot have one.
func checkNoRepositoryTx(tx *sql.Tx, p *model.Project) error {
	if p.Inbox {
		return errInboxRepo(p.Prefix)
	}
	at := ""
	if p.RepoPath != nil {
		at = *p.RepoPath
	} else {
		var err error
		if at, err = runnerPathTx(tx, p.ID); err != nil {
			return err
		}
	}
	if at != "" {
		return fmt.Errorf("%w: project %s already has a repository at %s", ErrConflict, p.Prefix, at)
	}
	return nil
}

// repoCreateListTx is the default list without the server's own machine: a job
// is only queued when that machine is not the one to make the repository.
func repoCreateListTx(tx *sql.Tx) ([]projectRunnerRow, error) {
	list, err := runnerListTx(tx, "")
	return slices.DeleteFunc(list, func(e projectRunnerRow) bool { return e.runnerID == model.LocalRunnerID }), err
}

// StartRunnerRepository asks a Remote Runner to make the repository of a
// project (git init, or git clone when cloneURL is set). It returns nil when
// the repository belongs on the server's own machine, which the caller then
// makes itself. The runner is the first one online of the default list, because
// a project with a runner of its own already has a path there. With none online
// the job waits. When it ends, finishRunnerJobTx records the path, so neither a
// restart of the server nor a caller that has gone loses it.
func (s *Store) StartRunnerRepository(ctx context.Context, actor, prefix, cloneURL string) (*model.RunnerJob, error) {
	return s.startRepository(ctx, actor, prefix, cloneURL, "")
}

// StartRepositoryOnRunner asks one runner for a new local repository. Neither
// the default list nor the server's own machine takes its place, so it never
// returns nil without an error.
func (s *Store) StartRepositoryOnRunner(ctx context.Context, actor, prefix, runnerID string) (*model.RunnerJob, error) {
	return s.startRepository(ctx, actor, prefix, "", runnerID)
}

func (s *Store) startRepository(ctx context.Context, actor, prefix, cloneURL, pinnedID string) (*model.RunnerJob, error) {
	var out *model.RunnerJob
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		if err := checkNoRepositoryTx(tx, p); err != nil {
			return err
		}
		var busy int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM runner_jobs WHERE project_id = ? AND kind = ? AND state IN ('waiting', 'running')`,
			p.ID, model.RunnerJobRepoCreate).Scan(&busy); err != nil {
			return fmt.Errorf("find an earlier repository job: %w", err)
		}
		if busy > 0 {
			return fmt.Errorf("%w: the repository of project %s is already being created", ErrConflict, p.Prefix)
		}
		listed, err := projectRunnersTx(tx, p.ID)
		if err != nil {
			return fmt.Errorf("list project runners: %w", err)
		}
		if len(listed) > 0 && pinnedID == "" {
			// Only local is left: any other runner has a path.
			return nil
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		list, of := []projectRunnerRow{{runnerID: pinnedID}}, "this Ask chat"
		if pinnedID == "" {
			of = runnerListOwner("")
			if list, err = runnerListTx(tx, ""); err != nil {
				return err
			}
		}
		// The server makes a repository without the worker of its own machine, so
		// local is always ready: only a runner before it that is online comes first.
		local := slices.IndexFunc(list, func(e projectRunnerRow) bool { return e.runnerID == model.LocalRunnerID })
		if local >= 0 {
			list = list[:local]
		}
		kind := model.RunnerJobKinds[model.RunnerJobRepoCreate]
		c := chooseRunner(list, runners, kind.Tool, kind.NeedsPath, kind.MinProtocol, of)
		switch {
		case local >= 0 && !c.Online:
			return nil
		case c.RunnerID == "":
			return fmt.Errorf("%w: %s", ErrInvalid, c.Reason)
		}
		row, _, err := s.enqueueRunnerJobTx(tx, model.RunnerJobSpec{
			Key: model.RunnerJobRepoCreate + "/" + p.ID + "/" + ulid.Make().String(), Kind: model.RunnerJobRepoCreate, ProjectID: p.ID, PinnedRunnerID: pinnedID,
			Payload: repoCreatePayload{Actor: actor, RepoCreate: model.RepoCreate{Prefix: p.Prefix, Name: p.Name,
				Description: p.Description, CloneURL: cloneURL, Owner: repoOwner(p.ID, cloneURL)}},
		})
		if err != nil {
			return err
		}
		if out, err = s.runnerJobViewTx(tx, row); err != nil {
			return err
		}
		return s.describeJobTx(tx, runners, row, out)
	})
	return out, err
}

// recordRunnerRepositoryTx puts the runner that made a repository, with its
// path, on the project's list. It returns why it did not when the project got a
// repository or a runner list of its own in the meantime.
func (s *Store) recordRunnerRepositoryTx(tx *sql.Tx, j *runnerJobRow, result json.RawMessage) (string, error) {
	var reply repoCreateReply
	if err := json.Unmarshal(result, &reply); err != nil {
		return "The answer of the runner could not be read", nil
	}
	if reply.Error != nil {
		// The reason is shown as such, and the API says again what kind it is.
		return strings.TrimPrefix(reply.Error.Message, ErrInvalid.Error()+": "), nil
	}
	path := reply.Output
	if !strings.HasPrefix(path, "/") {
		return "The runner did not say where the repository is", nil
	}
	var in repoCreatePayload
	var raw, prefix, runner string
	if err := tx.QueryRow(`SELECT j.payload, p.prefix, r.name FROM runner_jobs j JOIN projects p ON p.id = j.project_id JOIN runners r ON r.id = j.runner_id WHERE j.id = ?`,
		j.id).Scan(&raw, &prefix, &runner); err != nil {
		return "", fmt.Errorf("read the repository job: %w", err)
	}
	if raw == "" {
		return fmt.Sprintf("The repository was made at %s on %s, but the request for it is gone, so it was not added to project %s", path, runner, prefix), nil
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "", fmt.Errorf("read the payload of the repository job: %w", err)
	}
	p, err := projectByPrefix(tx, prefix)
	if err != nil {
		return "", err
	}
	list, err := projectRunnersTx(tx, p.ID)
	if err != nil {
		return "", fmt.Errorf("list project runners: %w", err)
	}
	if p.Inbox || p.RepoPath != nil || len(list) > 0 {
		return fmt.Sprintf("The repository was made at %s on %s, but the settings of project %s changed in the meantime, so it was not added to them", path, runner, prefix), nil
	}
	if in.CloneURL == "" {
		// Nowhere to open pull requests, as in SetProjectRepository.
		if _, err := tx.Exec(`UPDATE projects SET integration = ? WHERE id = ?`, model.IntegrationLocalMerge, p.ID); err != nil {
			return "", fmt.Errorf("set the integration of a project: %w", err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO project_runners (project_id, runner_id, position, repo_path, path_check) VALUES (?, ?, 0, ?, '')`,
		p.ID, j.runnerID, path); err != nil {
		return "", fmt.Errorf("add project runner: %w", err)
	}
	if _, err := tx.Exec(`UPDATE projects SET updated_at = ? WHERE id = ?`, nowString(), p.ID); err != nil {
		return "", fmt.Errorf("touch project: %w", err)
	}
	if err := s.enqueueRepoChecksTx(tx, p.ID); err != nil {
		return "", err
	}
	return "", appendEvent(tx, in.Actor, "project.updated", p.ID, nil, map[string]any{"prefix": p.Prefix})
}

// RepoCreations returns, by project prefix, the repository a runner was asked
// to make: one that is not there yet, or the last try when it failed. A project
// that has a repository is left out.
func (s *Store) RepoCreations(ctx context.Context) (map[string]*model.RepoCreation, error) {
	out := map[string]*model.RepoCreation{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		jobs, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE kind = ? AND project_id IN (
			SELECT p.id FROM projects p WHERE p.repo_path IS NULL
			AND NOT EXISTS (SELECT 1 FROM project_runners pr WHERE pr.project_id = p.id AND pr.runner_id <> 'local'))
			ORDER BY created_at, id`, scanRunnerJobRow, model.RunnerJobRepoCreate)
		if err != nil {
			return fmt.Errorf("list repository jobs: %w", err)
		}
		if len(jobs) == 0 {
			return nil
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		for i := range jobs {
			v, err := s.runnerJobViewTx(tx, &jobs[i])
			if err != nil {
				return err
			}
			// Only the newest try counts.
			delete(out, v.ProjectPrefix)
			if v.State == model.RunnerJobSucceeded || v.State == model.RunnerJobCanceled {
				continue
			}
			if err := s.describeJobTx(tx, runners, &jobs[i], v); err != nil {
				return err
			}
			c := &model.RepoCreation{JobID: v.ID, State: v.State, Runner: v.Runner, Wait: v.Wait, Error: v.Error}
			if v.Wait != nil {
				c.Runner = v.Wait.Runner
			}
			out[v.ProjectPrefix] = c
		}
		return nil
	})
	return out, err
}
