package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func (e *runnerEnv) choose(tool, kind string) model.RunnerChoice {
	e.Helper()
	c, err := e.s.ChooseRunner(e.ctx, e.projectID(), tool, kind)
	e.must(err)
	return c
}

func (e *runnerEnv) wantChoice(got, want model.RunnerChoice) {
	e.Helper()
	if got != want {
		e.Fatalf("choice = %+v, want %+v", got, want)
	}
}

// noPath leaves the project without a repo_path.
func (e *runnerEnv) noPath() {
	e.Helper()
	none := ""
	_, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{RepoPath: &none})
	e.must(err)
}

func TestChooseRunner(t *testing.T) {
	e := newRunnerEnv(t)
	const refine = model.RunnerJobAIRefine
	e.wantChoice(e.choose("claude", refine), model.RunnerChoice{RunnerID: "local", Name: "local", Online: true})

	a, b := e.online("a"), e.online("b")
	e.list("a=/a", "b=/b")
	e.wantChoice(e.choose("claude", refine), model.RunnerChoice{Queued: true, RunnerID: a, Name: "a", RepoPath: "/a", Online: true})

	// The next one stands in while the first is away.
	e.t = e.t.Add(2 * time.Minute)
	e.beat(b)
	e.wantChoice(e.choose("claude", refine), model.RunnerChoice{Queued: true, RunnerID: b, Name: "b", RepoPath: "/b", Online: true})
	// With nobody online the work waits for the first.
	e.t = e.t.Add(2 * time.Minute)
	e.wantChoice(e.choose("claude", refine), model.RunnerChoice{Queued: true, RunnerID: a, Name: "a", RepoPath: "/a"})

	// A runner that does not know the kind yet is as good as away.
	e.beatWith(a, model.RunnerHeartbeat{InstanceID: "i-" + a, Protocol: 1})
	e.wantChoice(e.choose("claude", refine), model.RunnerChoice{Queued: true, RunnerID: a, Name: "a", RepoPath: "/a"})

	only := model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"claude": {Found: true}}}
	e.beatWith(a, model.RunnerHeartbeat{InstanceID: "i-" + a, Capabilities: only})
	e.beatWith(b, model.RunnerHeartbeat{InstanceID: "i-" + b, Capabilities: only})
	e.wantChoice(e.choose("codex", refine), model.RunnerChoice{Queued: true, Reason: "No runner of this project has codex"})

	e.noPath()
	e.list("local")
	e.wantChoice(e.choose("claude", refine), model.RunnerChoice{Queued: true, Reason: "No runner of this project has a path to the repository"})
	// Work that reads no repository needs no path.
	e.wantChoice(e.choose("claude", model.RunnerJobAIBlanks), model.RunnerChoice{Queued: true, RunnerID: "local", Name: "local"})

	c, err := e.s.ChooseRunner(e.ctx, "", "claude", model.RunnerJobAITranslate)
	e.must(err)
	e.wantChoice(c, model.RunnerChoice{RunnerID: "local", Name: "local", Online: true})
	_, err = e.s.SetDefaultRunners(e.ctx, "test", []string{"b"})
	e.must(err)
	c, err = e.s.ChooseRunner(e.ctx, "", "claude", model.RunnerJobAITranslate)
	e.must(err)
	e.wantChoice(c, model.RunnerChoice{Queued: true, RunnerID: b, Name: "b", Online: true})
}

func TestOlderRunnerGetsNoAIJob(t *testing.T) {
	e := newRunnerEnv(t)
	a, b := e.online("a"), e.online("b")
	e.list("a=/a", "b=/b")
	e.dropJobs()
	e.beatWith(a, model.RunnerHeartbeat{InstanceID: "i-" + a, Protocol: 1})
	e.enqueue(model.RunnerJobSpec{Key: "refinement/r/run/1", Kind: model.RunnerJobAIRefine, Tool: "claude", ProjectID: e.projectID()})
	if out := e.claimN(a, model.RunnerClassAI, 1); len(out.Jobs) != 0 {
		t.Fatalf("a runner of protocol 1 got %+v", out.Jobs)
	}
	// It does not keep the job from the next one either.
	out := e.claimN(b, model.RunnerClassAI, 1)
	if len(out.Jobs) != 1 || out.Jobs[0].RepoPath != "/b" {
		t.Fatalf("jobs = %+v, want one with b's path", out.Jobs)
	}
}

type awaited struct {
	j   *model.RunnerJob
	err error
}

func (e *runnerEnv) await(id string) (<-chan awaited, <-chan string) {
	done, changes := make(chan awaited, 1), make(chan string, 20)
	go func() {
		j, err := e.s.AwaitRunnerJob(e.Context(), id, func(j *model.RunnerJob) { changes <- j.State })
		done <- awaited{j, err}
	}()
	return done, changes
}

func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	var v T
	select {
	case v = <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing arrived")
	}
	return v
}

func TestAwaitRunnerJob(t *testing.T) {
	e := newRunnerEnv(t)
	a := e.online("a")
	e.list("a=/a")
	e.dropJobs()
	j := e.enqueue(model.RunnerJobSpec{Key: "k/1", Kind: model.RunnerJobAIBlanks, Tool: "claude", ProjectID: e.projectID()})
	done, changes := e.await(j.ID)
	if got := recv(t, changes); got != model.RunnerJobWaiting {
		t.Fatalf("first change = %s", got)
	}
	claimed := e.claimN(a, model.RunnerClassAI, 1).Jobs[0]
	if got := recv(t, changes); got != model.RunnerJobRunning {
		t.Fatalf("change after the claim = %s", got)
	}
	e.must(e.report(a, &claimed, model.RunnerOutcomeSuccess))
	got := recv(t, done)
	if got.err != nil || got.j.State != model.RunnerJobSucceeded || string(got.j.Result) != `{"ok":true}` {
		t.Fatalf("awaited %+v, %v", got.j, got.err)
	}
	// The same result again changes nothing.
	e.wantErr(e.report(a, &claimed, model.RunnerOutcomeFailure), ErrConflict, "no longer current")
	e.wantState(j.ID, model.RunnerJobSucceeded, "")
}

func TestAwaitRunnerJobEndsWhenNobodyIsLeft(t *testing.T) {
	e := newRunnerEnv(t)
	e.online("a")
	e.list("a=/a")
	e.dropJobs()
	j := e.enqueue(model.RunnerJobSpec{Key: "k/1", Kind: model.RunnerJobAIRefine, Tool: "claude", ProjectID: e.projectID()})
	done, changes := e.await(j.ID)
	recv(t, changes)
	e.noPath()
	e.list("local")
	if got := recv(t, done); got.err != nil || got.j.State != model.RunnerJobFailed || got.j.Error != "No runner of this project has a path to the repository" {
		t.Fatalf("awaited %+v, %v", got.j, got.err)
	}
}

func TestAwaitRunnerJobStopsWithItsContext(t *testing.T) {
	e := newRunnerEnv(t)
	e.online("a")
	e.list("a=/a")
	j := e.enqueue(model.RunnerJobSpec{Key: "k/1", Kind: model.RunnerJobAIRefine, Tool: "claude", ProjectID: e.projectID()})
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	if _, err := e.s.AwaitRunnerJob(ctx, j.ID, nil); err == nil {
		t.Fatal("no error")
	}
	e.wantState(j.ID, model.RunnerJobWaiting, "")
}

func (e *runnerEnv) task() model.DisplayID {
	e.Helper()
	v, err := e.s.CreateTask(e.ctx, "test", "RUN", model.CreateTaskInput{Title: "x"})
	e.must(err)
	id, err := model.ParseDisplayID(v.DisplayID)
	e.must(err)
	return id
}

func (e *runnerEnv) refinement() string {
	e.Helper()
	r, _, err := e.s.StartRefinement(e.ctx, "test", e.task())
	e.must(err)
	return r.ID
}

func TestRunnerWorkOutlivesTheServer(t *testing.T) {
	e := newRunnerEnv(t)
	keep, drop := e.refinement(), e.refinement()

	k := model.RunnerWorkRefinement + "/" + keep
	e.must(e.s.SaveRunnerWork(e.ctx, model.RunnerWork{Key: k, State: json.RawMessage(`{"attempt":1}`)}))
	e.must(e.s.SaveRunnerWork(e.ctx, model.RunnerWork{Key: k, State: json.RawMessage(`{"attempt":2}`)}))
	n, err := e.s.InterruptRefinements(e.ctx, "restarted")
	e.must(err)
	if n != 1 {
		t.Fatalf("interrupted %d, want 1", n)
	}
	for id, want := range map[string]model.RefinementState{keep: model.RefinementRunning, drop: model.RefinementFailed} {
		var got string
		e.must(e.s.db.QueryRow(`SELECT state FROM refinements WHERE id = ?`, id).Scan(&got))
		if got != string(want) {
			t.Errorf("refinement %s is %s, want %s", id, got, want)
		}
	}
	works, err := e.s.RunnerWorks(e.ctx)
	e.must(err)
	if len(works) != 1 || works[0].Key != k || string(works[0].State) != `{"attempt":2}` {
		t.Fatalf("works = %+v", works)
	}

	j := e.enqueue(model.RunnerJobSpec{Key: k + "/run/1", Kind: model.RunnerJobAIBlanks, Tool: "claude"})
	other := e.enqueue(model.RunnerJobSpec{Key: k + "x/run/1", Kind: model.RunnerJobAIBlanks, Tool: "claude"})
	e.must(e.s.FinishRunnerWork(e.ctx, k))
	e.wantState(j.ID, model.RunnerJobCanceled, "")
	e.wantState(other.ID, model.RunnerJobWaiting, "")
	if works, err = e.s.RunnerWorks(e.ctx); err != nil || len(works) != 0 {
		t.Fatalf("works = %+v, %v", works, err)
	}
}

// Every interrupt statement has the condition, so check that each one runs.
func TestInterruptStatementsAreValid(t *testing.T) {
	e := newRunnerEnv(t)
	for name, fn := range map[string]func(context.Context) (int, error){
		"sorts": e.s.InterruptInboxSorts, "searches": e.s.InterruptAISearches,
		"analyses": e.s.InterruptRefineAnalyses, "scans": e.s.InterruptRelationScans,
	} {
		if n, err := fn(e.ctx); n != 0 || err != nil {
			t.Errorf("%s: %d, %v", name, n, err)
		}
	}
}

func TestRunnerJobImageTask(t *testing.T) {
	e := newRunnerEnv(t)
	a, b := e.online("a"), e.online("b")
	e.list("a=/a")
	e.dropJobs()
	rc := model.PackRefineContext(model.RefineContext{TaskID: "task", ImageIDs: []string{"shown", "hidden"}, Attached: map[string]model.RefineImage{"shown": {}}})
	e.enqueue(model.RunnerJobSpec{Key: "k/1", Kind: model.RunnerJobAIRefine, Tool: "claude", ProjectID: e.projectID(),
		Payload: model.RunnerAIPayload{Backend: "claude", Context: &rc}})
	j := e.claimN(a, model.RunnerClassAI, 1).Jobs[0]

	task, err := e.s.RunnerJobImageTask(e.ctx, a, j.ID, j.ClaimToken, "shown")
	e.must(err)
	if task != "task" {
		t.Errorf("task = %q", task)
	}
	_, err = e.s.RunnerJobImageTask(e.ctx, a, j.ID, j.ClaimToken, "hidden")
	e.wantErr(err, ErrNotFound, "hidden")
	_, err = e.s.RunnerJobImageTask(e.ctx, b, j.ID, j.ClaimToken, "shown")
	e.wantErr(err, ErrConflict, "no longer current")
	_, err = e.s.RunnerJobImageTask(e.ctx, a, j.ID, "mpjc_other", "shown")
	e.wantErr(err, ErrConflict, "no longer current")
}

func TestUsageOfARunnerIsItsOwn(t *testing.T) {
	e := newRunnerEnv(t)
	a := e.online("a")
	_, err := e.s.StartRunnerProbe(e.ctx, "a", model.RunnerProbeInput{Kind: model.RunnerJobProbeUsage, Backend: "codex"})
	e.must(err)
	j := e.mustClaim(a)
	info := json.RawMessage(`{"unifiedWindows":{"five_hour":{"utilization":0.5,"resetsAt":1767400000}}}`)
	e.must(e.s.ReportRunnerJob(e.ctx, a, j.ID, model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeSuccess, Result: info}))
	for _, c := range []struct {
		runner, backend string
		want            bool
	}{{a, "codex", true}, {a, "claude", false}, {model.LocalRunnerID, "codex", false}} {
		rl, err := e.s.LatestAgentRateLimit(e.ctx, c.runner, c.backend)
		e.must(err)
		if (rl.FiveHour != nil) != c.want {
			t.Errorf("%s on %s: %+v, want a value: %t", c.backend, c.runner, rl, c.want)
		}
	}
}

func TestAutoRefineFollowsTheRunnerList(t *testing.T) {
	e := newRunnerEnv(t)
	on, none := true, ""
	set := func() error {
		_, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{RepoPath: &none, RefineAutoStart: &on})
		return err
	}
	e.wantErr(set(), ErrInvalid, "refine_auto_start needs")
	e.noPath()
	e.list("local")
	e.wantErr(set(), ErrInvalid, "refine_auto_start needs")
	a := e.online("a")
	e.list("a=/a")
	e.must(set())

	e.task()
	count := func() int {
		ids, err := e.s.RefineAutoStartCandidates(e.ctx, time.Now().Add(time.Hour), 5)
		e.must(err)
		return len(ids)
	}
	if n := count(); n != 1 {
		t.Fatalf("candidates = %d, want 1", n)
	}
	e.t = e.t.Add(2 * time.Minute)
	if n := count(); n != 0 {
		t.Fatalf("candidates with the runner away = %d, want 0", n)
	}
	e.beat(a)
	if n := count(); n != 1 {
		t.Fatalf("candidates with the runner back = %d, want 1", n)
	}
	// The last path cannot go while automatic refine is on.
	for _, in := range [][]model.ProjectRunnerInput{{}, {{Runner: "local"}}} {
		_, err := e.s.SetProjectRunners(e.ctx, "test", "RUN", in)
		e.wantErr(err, ErrInvalid, "refine_auto_start needs")
	}
	name := "Renamed"
	_, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{Name: &name})
	e.must(err)
}

func TestRunnerUnavailable(t *testing.T) {
	e := newRunnerEnv(t)
	const kind = model.RunnerJobGitReadMergeFiles
	want := func(pinned, want string) {
		t.Helper()
		got, err := e.s.RunnerUnavailable(e.ctx, e.projectID(), pinned, kind)
		e.must(err)
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if _, err := e.s.RunnerUnavailable(e.ctx, e.projectID(), "", "none"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unknown kind: %v", err)
	}
	studio := e.add("studio")
	e.list("studio=/work")
	want("", "Runner studio has not connected yet")
	e.beatWith(studio, model.RunnerHeartbeat{Protocol: model.RunnerProtocol - 1})
	want("", "Runner studio needs a newer milepost for this")
	want(studio, "Runner studio needs a newer milepost for this")
	e.beatWith(studio, model.RunnerHeartbeat{})
	want("", "")
	want(studio, "")

	// A session stays on its runner, whoever else is in the list.
	air := e.add("air")
	want(air, "Runner air has not connected yet")
	e.t = e.t.Add(time.Hour)
	want("", "Runner studio is offline")
	e.beat(air)
	want("", "Runner studio is offline")
	e.list("studio=/work", "air=/work")
	want("", "")
	want(studio, "Runner studio is offline")
	disabled := false
	_, err := e.s.UpdateRunner(e.ctx, "studio", model.UpdateRunnerInput{Enabled: &disabled})
	e.must(err)
	want(studio, "Runner studio is disabled")
}

func TestRemoteRunnerListed(t *testing.T) {
	e := newRunnerEnv(t)
	want := func(listed bool) {
		e.Helper()
		got, err := e.s.RemoteRunnerListed(e.ctx)
		e.must(err)
		if got != listed {
			e.Fatalf("listed = %v, want %v", got, listed)
		}
	}
	e.add("a")
	e.add("b")
	want(false)
	_, err := e.s.SetProjectRunners(e.ctx, "test", "RUN", []model.ProjectRunnerInput{{Runner: model.LocalRunnerID}})
	e.must(err)
	want(false)

	// A runner that is offline still counts.
	_, err = e.s.SetProjectRunners(e.ctx, "test", "RUN", []model.ProjectRunnerInput{{Runner: "a", RepoPath: "/a"}})
	e.must(err)
	want(true)
	off, on := false, true
	_, err = e.s.UpdateRunner(e.ctx, "a", model.UpdateRunnerInput{Enabled: &off})
	e.must(err)
	want(false)
	_, err = e.s.UpdateRunner(e.ctx, "a", model.UpdateRunnerInput{Enabled: &on})
	e.must(err)
	want(true)
	_, err = e.s.RevokeRunner(e.ctx, "a")
	e.must(err)
	want(false)

	_, err = e.s.SetDefaultRunners(e.ctx, "test", []string{"b"})
	e.must(err)
	want(true)
}
