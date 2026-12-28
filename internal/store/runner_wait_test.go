package store

import (
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func (e *runnerEnv) newTask(title string) string {
	e.Helper()
	d, err := e.s.CreateTask(e.ctx, "test", "RUN", model.CreateTaskInput{Title: title})
	e.must(err)
	return d.DisplayID
}

func TestRunnerJobSaysWhatItIsForAndWaitsFor(t *testing.T) {
	e := newRunnerEnv(t)
	studio := e.online("studio")
	e.list("studio=/src")
	e.dropJobs()
	task := e.newTask("Waits")
	id, err := model.ParseDisplayID(task)
	e.must(err)
	a, err := e.s.CreateAgentSession(e.ctx, "test", id, model.NewAgentSession{ConversationID: "c", Prompt: "go", WaitsForRunner: true})
	e.must(err)
	job, err := e.s.CreateStartJob(e.ctx, "test", id, a.ID)
	e.must(err)
	rc, _, err := e.s.StartRefinement(e.ctx, "test", id)
	e.must(err)

	for key, session := range map[string]string{
		"agent/start-" + a.ID + "/git.fetch/abc/1/1":    a.ID,
		"agent/finish-" + job.ID + "/git.fetch/abc/1/1": a.ID,
		"refinement/" + rc.ID + "/run/1":                "",
	} {
		j := e.enqueue(model.RunnerJobSpec{Key: key, Kind: model.RunnerJobGitFetch, ProjectID: e.projectID()})
		got, err := e.s.GetRunnerJob(e.ctx, j.ID)
		e.must(err)
		if got.DisplayID != task || got.SessionID != session {
			t.Errorf("%s: task %q, session %q", key, got.DisplayID, got.SessionID)
		}
		if got.Wait == nil || got.Wait.Runner != "studio" || got.Wait.Status != model.RunnerOnline || got.Wait.Reason != "" {
			t.Errorf("%s: wait = %+v", key, got.Wait)
		}
	}
	other := e.enqueue(model.RunnerJobSpec{Key: "once/x/1", Kind: model.RunnerJobGitFetch, ProjectID: e.projectID()})

	seen := e.t
	e.t = e.t.Add(time.Hour)
	jobs, err := e.s.ListRunnerJobs(e.ctx, model.RunnerJobWaiting, "")
	e.must(err)
	if len(jobs) != 4 {
		t.Fatalf("%d jobs wait", len(jobs))
	}
	for _, j := range jobs {
		if w := j.Wait; w == nil || w.Reason != "Runner studio is offline" || w.Since == nil || !w.Since.Equal(seen) {
			t.Errorf("%s: wait = %+v", j.Key, w)
		}
		if j.ID == other.ID && j.DisplayID != "" {
			t.Errorf("a job for no task names %s", j.DisplayID)
		}
	}
	runs, err := e.s.ListRunningRefinements(e.ctx)
	e.must(err)
	if len(runs) != 1 || runs[0].RunnerWait == nil || runs[0].RunnerWait.Runner != "studio" {
		t.Fatalf("running = %+v", runs)
	}

	e.beat(studio)
	e.mustClaim(studio)
	jobs, err = e.s.ListRunnerJobs(e.ctx, model.RunnerJobRunning, "")
	e.must(err)
	if len(jobs) != 1 || jobs[0].Wait != nil {
		t.Fatalf("running jobs = %+v", jobs)
	}
}

func TestListRunnersNamesLiveSessions(t *testing.T) {
	e := newRunnerEnv(t)
	studio := e.online("studio")
	task := e.newTask("Live")
	id, err := model.ParseDisplayID(task)
	e.must(err)
	a, err := e.s.CreateAgentSession(e.ctx, "test", id, model.NewAgentSession{ConversationID: "c", Prompt: "go", WaitsForRunner: true})
	e.must(err)
	sessions := func() []model.RunnerSession {
		rs, err := e.s.ListRunners(e.ctx)
		e.must(err)
		return rs[1].Sessions
	}
	if got := sessions(); len(got) != 0 {
		t.Fatalf("a start that waits is on %+v", got)
	}
	e.must(e.s.UpdateAgentSession(e.ctx, a.ID, model.AgentSessionUpdate{RunnerID: &studio}))
	got := sessions()
	if len(got) != 1 || got[0].DisplayID != task || got[0].SessionID != a.ID || got[0].Title != "Live" || got[0].Kind != model.AgentKindTask {
		t.Fatalf("sessions = %+v", got)
	}
}

func TestChooseNamedRunner(t *testing.T) {
	e := newRunnerEnv(t)
	choose := func(name, tool string) (model.RunnerChoice, error) {
		return e.s.ChooseNamedRunner(e.ctx, e.projectID(), name, tool, model.RunnerJobWorktreeCreate)
	}
	c, err := choose("local", "claude")
	e.must(err)
	if c.Queued {
		t.Fatal("a project without a list uses the queue")
	}
	e.online("studio")
	e.add("attic")
	e.online("other")
	e.list("studio=/src", "attic=/attic")
	c, err = choose("attic", "claude")
	e.must(err)
	if c.Name != "attic" || c.Online || c.RepoPath != "/attic" {
		t.Fatalf("choice = %+v", c)
	}
	_, err = choose("other", "claude")
	e.wantErr(err, ErrInvalid, "runner other is not in the runner list of this project")
	_, err = choose("local", "claude")
	e.wantErr(err, ErrInvalid, "not in the runner list")
}

func TestHeartbeatKeepsOnlyHTTPSPreviews(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.add("studio")
	want := model.RunnerPreview{Worktree: "/w/a", URL: "https://studio.example.ts.net:8443/a/"}
	e.beatWith(id, model.RunnerHeartbeat{Previews: []model.RunnerPreview{want,
		{Worktree: "/w/b", URL: "http://127.0.0.1:3900/b/"}, {Worktree: "/w/c", URL: "javascript:alert(1)"},
		{Worktree: "/w/d", URL: "https://user:pw@example.com/"}, {Worktree: "", URL: "https://example.com/"}}})
	r, err := e.s.RunnerByID(e.ctx, id)
	e.must(err)
	if len(r.Previews) != 1 || r.Previews[0] != want {
		t.Fatalf("previews = %+v", r.Previews)
	}
}
