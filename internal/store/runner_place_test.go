package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// waitingStart adds a session whose start waits for a runner.
func (e *runnerEnv) waitingStart() (string, model.DisplayID) {
	e.Helper()
	id := e.task()
	a, err := e.s.CreateAgentSession(e.ctx, "test", id, model.NewAgentSession{PermissionMode: "auto", WaitsForRunner: true})
	e.must(err)
	return a.ID, id
}

func TestSessionPlace(t *testing.T) {
	e := newRunnerEnv(t)
	studio := e.online("studio")
	e.list("studio=/r")
	sid, _ := e.waitingStart()

	place := func(wantRunner, wantRepo string) {
		t.Helper()
		a, err := e.s.GetAgentSession(e.ctx, sid)
		e.must(err)
		repo, err := e.s.AgentSessionRepo(e.ctx, sid)
		e.must(err)
		if a.RunnerID != wantRunner || repo != wantRepo {
			t.Fatalf("place = %q %q, want %q %q", a.RunnerID, repo, wantRunner, wantRepo)
		}
	}
	place("", "")
	var path string
	e.must(e.s.db.QueryRow(`SELECT repo_path FROM project_runners WHERE runner_id = ?`, studio).Scan(&path))
	e.must(e.s.UpdateAgentSession(e.ctx, sid, model.AgentSessionUpdate{RunnerID: &studio}))
	place(studio, path)

	// The worktree is still there when the runner leaves the list.
	e.list()
	place(studio, path)

	local := e.session()
	a, err := e.s.GetAgentSession(e.ctx, local)
	e.must(err)
	if a.RunnerID != model.LocalRunnerID || a.RunnerRepoPath != "" {
		t.Fatalf("a session without a runner list is at %q %q", a.RunnerID, a.RunnerRepoPath)
	}
}

func TestDiscardWaitingStart(t *testing.T) {
	e := newRunnerEnv(t)
	sid, _ := e.waitingStart()
	e.wantErr(e.s.DiscardAutoStart(e.ctx, "test", sid), ErrInvalid, "was not auto started")
	e.must(e.s.DiscardStart(e.ctx, "test", sid))
	if _, err := e.s.GetAgentSession(e.ctx, sid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the session is still there: %v", err)
	}
}

func TestPlannedJobsOutliveTheServer(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.task()
	plain, err := e.s.CreateAgentJob(e.ctx, "test", id, model.AgentJobFinish, nil, "Done")
	e.must(err)
	planned, err := e.s.CreateAgentJob(e.ctx, "test", id, model.AgentJobFinish, nil, "Done")
	e.must(err)
	e.must(e.s.SaveAgentJobPlan(e.ctx, planned.ID, map[string]string{"method": "squash"}))

	n, err := e.s.FailRunningAgentJobs(e.ctx, "stopped")
	e.must(err)
	jobs, err := e.s.PlannedAgentJobs(e.ctx)
	e.must(err)
	if n != 1 || len(jobs) != 1 || jobs[0].ID != planned.ID || string(jobs[0].Plan) != `{"method":"squash"}` {
		t.Fatalf("failed %d, planned %+v", n, jobs)
	}
	e.wantErr(e.s.SaveAgentJobPlan(e.ctx, plain.ID, "x"), ErrConflict, "")
	_, err = e.s.CompleteAgentJob(e.ctx, planned.ID, nil, nil, "")
	e.must(err)
	if jobs, err = e.s.PlannedAgentJobs(e.ctx); err != nil || len(jobs) != 0 {
		t.Fatalf("planned after the end = %+v, %v", jobs, err)
	}
}

func TestRunnerCleanups(t *testing.T) {
	e := newRunnerEnv(t)
	studio, air := e.add("studio"), e.add("air")
	add := func(runner, path string) {
		t.Helper()
		e.must(e.s.AddRunnerCleanup(e.ctx, model.RunnerCleanup{RunnerID: runner, ProjectID: e.projectID(), SessionID: "s", RepoPath: "/r",
			WorktreePath: path, Branch: "b", Step: model.CleanupMerged, Target: "main", Reason: "offline"}))
	}
	open := func(want ...string) []model.RunnerCleanup {
		t.Helper()
		cs, err := e.s.OpenRunnerCleanups(e.ctx)
		e.must(err)
		var got []string
		for _, c := range cs {
			got = append(got, c.WorktreePath)
		}
		if len(got) != len(want) {
			t.Fatalf("open = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("open = %v, want %v", got, want)
			}
		}
		return cs
	}
	add(studio, "/w/1")
	add(studio, "/w/1")
	add(studio, "/w/2")
	add(air, "/w/1")
	cs := open("/w/1", "/w/2", "/w/1")
	if c := cs[0]; c.Step != model.CleanupMerged || c.Target != "main" || c.RepoPath != "/r" || c.Branch != "b" {
		t.Fatalf("cleanup = %+v", c)
	}
	e.must(e.s.CloseRunnerCleanup(e.ctx, cs[0].ID, "", ""))
	open("/w/2", "/w/1")
	// Nobody can remove a worktree on a machine whose runner is gone.
	_, err := e.s.RevokeRunner(e.ctx, "air")
	e.must(err)
	open("/w/2")
}
