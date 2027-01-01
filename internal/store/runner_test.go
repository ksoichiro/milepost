package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// runnerEnv is a store with a clock the test moves and a project without
// runners.
type runnerEnv struct {
	*testing.T
	s   *Store
	ctx context.Context
	t   time.Time
	// repo is the project's repo_path, which has to exist.
	repo string
}

var allTools = model.RunnerCapabilities{Tools: map[string]model.RunnerTool{
	"claude": {Found: true}, "codex": {Found: true}, "git": {Found: true}, "gh": {Found: true},
}}

func newRunnerEnv(t *testing.T) *runnerEnv {
	t.Helper()
	e := &runnerEnv{T: t, s: newTestStore(t), ctx: context.Background(), t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), repo: t.TempDir()}
	e.s.runners.now = func() time.Time { return e.t }
	if _, err := e.s.CreateProject(e.ctx, "test", model.CreateProjectInput{Prefix: "RUN", Name: "Runners", RepoPath: &e.repo}); err != nil {
		t.Fatal(err)
	}
	return e
}

func strPtr(s string) *string { return &s }

func (e *runnerEnv) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

func (e *runnerEnv) wantErr(err, want error, text string) {
	e.Helper()
	if !errors.Is(err, want) || !strings.Contains(err.Error(), text) {
		e.Fatalf("error = %v, want %v with %q", err, want, text)
	}
}

// add registers a runner and returns its ID. It has not connected yet.
func (e *runnerEnv) add(name string) string {
	e.Helper()
	en, err := e.s.AddRunner(e.ctx, name)
	e.must(err)
	reg, err := e.s.RegisterRunner(e.ctx, en.Code)
	e.must(err)
	return reg.RunnerID
}

func (e *runnerEnv) beatWith(id string, in model.RunnerHeartbeat) *model.RunnerHeartbeatReply {
	e.Helper()
	if in.InstanceID == "" {
		in.InstanceID, in.Starting = "i-"+id, true
	}
	if in.Protocol == 0 {
		in.Protocol = model.RunnerProtocol
	}
	if in.Capabilities.Tools == nil {
		in.Capabilities = allTools
	}
	out, err := e.s.HeartbeatRunner(e.ctx, id, in)
	e.must(err)
	return out
}

func (e *runnerEnv) beat(id string, held ...model.RunnerHeldJob) *model.RunnerHeartbeatReply {
	e.Helper()
	return e.beatWith(id, model.RunnerHeartbeat{Jobs: held})
}

// online adds a runner that has just sent a heartbeat.
func (e *runnerEnv) online(name string) string {
	e.Helper()
	id := e.add(name)
	e.beat(id)
	return id
}

func (e *runnerEnv) claimN(id, class string, slots int, known ...string) *model.RunnerClaimReply {
	e.Helper()
	out, err := e.s.ClaimRunnerJobs(e.ctx, id, model.RunnerClaimRequest{InstanceID: "i-" + id, Class: class, Slots: slots, KnownCanceled: known})
	e.must(err)
	return out
}

// claim takes one ops job, or returns nil.
func (e *runnerEnv) claim(id string) *model.RunnerClaimedJob {
	e.Helper()
	if out := e.claimN(id, model.RunnerClassOps, 1); len(out.Jobs) == 1 {
		return &out.Jobs[0]
	}
	return nil
}

func (e *runnerEnv) mustClaim(id string) *model.RunnerClaimedJob {
	e.Helper()
	j := e.claim(id)
	if j == nil {
		e.Fatalf("runner %s got no job", id)
	}
	return j
}

func (e *runnerEnv) enqueue(spec model.RunnerJobSpec) *model.RunnerJob {
	e.Helper()
	if spec.Kind == "" {
		spec.Kind = model.RunnerJobProbeVersions
	}
	j, _, err := e.s.EnqueueRunnerJob(e.ctx, spec)
	e.must(err)
	return j
}

// The kinds of this version are all repeatable and need no path. These two
// stand for the ones that follow.
const (
	testKindOneShot = "test.one_shot"
	testKindPath    = "test.path"
)

func withTestKinds(t *testing.T) {
	model.RunnerJobKinds[testKindOneShot] = model.RunnerJobKind{Class: model.RunnerClassOps}
	model.RunnerJobKinds[testKindPath] = model.RunnerJobKind{Class: model.RunnerClassOps, Repeatable: true, Tool: "git", NeedsPath: true}
	t.Cleanup(func() {
		delete(model.RunnerJobKinds, testKindOneShot)
		delete(model.RunnerJobKinds, testKindPath)
	})
}

func (e *runnerEnv) report(id string, j *model.RunnerClaimedJob, outcome string) error {
	in := model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: outcome}
	switch outcome {
	case model.RunnerOutcomeSuccess:
		in.Result = json.RawMessage(`{"ok":true}`)
	case model.RunnerOutcomeFailure:
		in.Error = "it broke"
	}
	return e.s.ReportRunnerJob(e.ctx, id, j.ID, in)
}

func (e *runnerEnv) wantState(id, state, errText string) *model.RunnerJob {
	e.Helper()
	j, err := e.s.GetRunnerJob(e.ctx, id)
	e.must(err)
	if j.State != state || j.Error != errText {
		e.Fatalf("job is %s with error %q, want %s with %q", j.State, j.Error, state, errText)
	}
	return j
}

func (e *runnerEnv) sweep() {
	e.Helper()
	e.must(e.s.SweepRunnerJobs(e.ctx))
}

func (e *runnerEnv) list(entries ...string) []model.ProjectRunner {
	e.Helper()
	var in []model.ProjectRunnerInput
	for _, v := range entries {
		name, path, _ := strings.Cut(v, "=")
		in = append(in, model.ProjectRunnerInput{Runner: name, RepoPath: path})
	}
	out, err := e.s.SetProjectRunners(e.ctx, "test", "RUN", in)
	e.must(err)
	return out
}

// dropJobs removes the path checks that saving a list starts.
func (e *runnerEnv) dropJobs() {
	e.Helper()
	_, err := e.s.db.Exec(`DELETE FROM runner_jobs`)
	e.must(err)
}

func (e *runnerEnv) projectID() string {
	e.Helper()
	p, err := e.s.GetProject(e.ctx, "RUN")
	e.must(err)
	return p.ID
}

func TestRunnerRegistration(t *testing.T) {
	e := newRunnerEnv(t)
	for _, name := range []string{"", "a b", "-x", strings.Repeat("a", 41), "日本"} {
		_, err := e.s.AddRunner(e.ctx, name)
		e.wantErr(err, ErrInvalid, "runner name")
	}
	_, err := e.s.AddRunner(e.ctx, "Local")
	e.wantErr(err, ErrConflict, "already exists")

	en, err := e.s.AddRunner(e.ctx, "studio")
	e.must(err)
	if en.Runner.Status != model.RunnerNotConnected || !en.ExpiresAt.Equal(e.t.Add(10*time.Minute)) {
		t.Fatalf("enrollment = %+v", en)
	}
	_, err = e.s.AddRunner(e.ctx, "STUDIO")
	e.wantErr(err, ErrConflict, "already exists")

	reg, err := e.s.RegisterRunner(e.ctx, " "+en.Code+"\n")
	e.must(err)
	if reg.Name != "studio" || reg.RunnerID != en.Runner.ID {
		t.Fatalf("registration = %+v", reg)
	}
	if id, err := e.s.RunnerIDByToken(e.ctx, reg.Token); err != nil || id != reg.RunnerID {
		t.Fatalf("token opens %q, %v", id, err)
	}
	_, err = e.s.RegisterRunner(e.ctx, en.Code)
	e.wantErr(err, ErrInvalid, "was used")

	// A new code replaces the older code at once and the token when used.
	first, err := e.s.NewRunnerCode(e.ctx, "studio")
	e.must(err)
	second, err := e.s.NewRunnerCode(e.ctx, "studio")
	e.must(err)
	_, err = e.s.RegisterRunner(e.ctx, first.Code)
	e.wantErr(err, ErrInvalid, "code is wrong")
	if _, err := e.s.RunnerIDByToken(e.ctx, reg.Token); err != nil {
		t.Fatalf("the token ended before the new code was used: %v", err)
	}
	_, err = e.s.RegisterRunner(e.ctx, second.Code)
	e.must(err)
	if _, err := e.s.RunnerIDByToken(e.ctx, reg.Token); !errors.Is(err, ErrRunnerRevoked) {
		t.Fatalf("the earlier token still works: %v", err)
	}

	late, err := e.s.NewRunnerCode(e.ctx, "studio")
	e.must(err)
	e.t = e.t.Add(10 * time.Minute)
	_, err = e.s.RegisterRunner(e.ctx, late.Code)
	e.wantErr(err, ErrInvalid, "expired")

	// Nothing that opens the server is stored as it is.
	var n int
	e.must(e.s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM runners WHERE token_hash LIKE 'mprt%') + (SELECT COUNT(*) FROM runner_enrollments WHERE code_hash LIKE 'mprc%')`).Scan(&n))
	if n != 0 {
		t.Fatal("a secret is stored in the clear")
	}
}

func TestRunnerStatus(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.add("studio")
	status := func() string {
		t.Helper()
		all, err := e.s.ListRunners(e.ctx)
		e.must(err)
		if len(all) != 2 || all[0].ID != model.LocalRunnerID {
			t.Fatalf("runners = %+v", all)
		}
		return all[1].Status
	}
	want := func(w string) {
		t.Helper()
		if got := status(); got != w {
			t.Fatalf("status = %s, want %s", got, w)
		}
	}
	want(model.RunnerNotConnected)
	e.beat(id)
	want(model.RunnerOnline)
	e.t = e.t.Add(59 * time.Second)
	want(model.RunnerOnline)
	e.t = e.t.Add(time.Second)
	want(model.RunnerOffline)
	if r := e.beatWith(id, model.RunnerHeartbeat{Protocol: model.RunnerProtocol + 1}); r.Supported || r.ServerProtocol != model.RunnerProtocol {
		t.Fatalf("reply = %+v", r)
	}
	want(model.RunnerServerOlder)
	e.enqueue(model.RunnerJobSpec{Key: "k", PinnedRunnerID: id})
	if e.claim(id) != nil {
		t.Fatal("a runner with an unknown protocol got a job")
	}
	e.beat(id)
	off := false
	_, err := e.s.UpdateRunner(e.ctx, "studio", model.UpdateRunnerInput{Enabled: &off})
	e.must(err)
	want(model.RunnerDisabled)
	if e.claim(id) != nil {
		t.Fatal("a disabled runner got a job")
	}
	r, err := e.s.UpdateRunner(e.ctx, "studio", model.UpdateRunnerInput{Name: strPtr("attic")})
	e.must(err)
	if r.Name != "attic" || r.Enabled {
		t.Fatalf("renamed runner = %+v", r)
	}
	_, err = e.s.UpdateRunner(e.ctx, "attic", model.UpdateRunnerInput{Name: strPtr("local")})
	e.wantErr(err, ErrConflict, "already exists")
	_, err = e.s.UpdateRunner(e.ctx, "local", model.UpdateRunnerInput{Name: strPtr("server")})
	e.wantErr(err, ErrInvalid, "renamed")
	_, err = e.s.UpdateRunner(e.ctx, "nobody", model.UpdateRunnerInput{})
	e.wantErr(err, ErrNotFound, "nobody")
}

func TestRevokeRunner(t *testing.T) {
	withTestKinds(t)
	e := newRunnerEnv(t)
	id := e.online("studio")
	e.list("studio=/Users/me/repo")
	e.dropJobs()
	project := e.projectID()

	free := e.enqueue(model.RunnerJobSpec{Key: "free", ProjectID: project})
	pinned := e.enqueue(model.RunnerJobSpec{Key: "pinned", PinnedRunnerID: id})
	oneShot := e.enqueue(model.RunnerJobSpec{Key: "one-shot", Kind: testKindOneShot, ProjectID: project})
	canceled := e.enqueue(model.RunnerJobSpec{Key: "canceled", ProjectID: project})
	jobs := e.claimN(id, model.RunnerClassOps, 10).Jobs
	if len(jobs) != 4 {
		t.Fatalf("claimed %d jobs, want 4", len(jobs))
	}
	waiting := e.enqueue(model.RunnerJobSpec{Key: "waiting", PinnedRunnerID: id})
	_, err := e.s.CancelRunnerJob(e.ctx, canceled.ID)
	e.must(err)

	r, err := e.s.RevokeRunner(e.ctx, "studio")
	e.must(err)
	if r.Status != model.RunnerRevoked {
		t.Fatalf("status = %s", r.Status)
	}
	e.wantState(free.ID, model.RunnerJobWaiting, "")
	e.wantState(pinned.ID, model.RunnerJobFailed, "Runner revoked")
	e.wantState(oneShot.ID, model.RunnerJobFailed, "Runner revoked")
	e.wantState(waiting.ID, model.RunnerJobFailed, "Runner revoked")
	e.wantState(canceled.ID, model.RunnerJobCanceled, "")
	for i := range jobs {
		if err := e.report(id, &jobs[i], model.RunnerOutcomeSuccess); !errors.Is(err, ErrRunnerRevoked) {
			t.Fatalf("report after revoke: %v", err)
		}
	}
	if _, err := e.s.HeartbeatRunner(e.ctx, id, model.RunnerHeartbeat{InstanceID: "x", Starting: true}); !errors.Is(err, ErrRunnerRevoked) {
		t.Fatalf("heartbeat after revoke: %v", err)
	}
	// The list still shows it, and the name is free for another machine.
	list, err := e.s.ProjectRunners(e.ctx, "RUN")
	e.must(err)
	if len(list) != 1 || list[0].Status != model.RunnerRevoked {
		t.Fatalf("project runners = %+v", list)
	}
	e.add("studio")
	_, err = e.s.RevokeRunner(e.ctx, "local")
	e.wantErr(err, ErrInvalid, "cannot be revoked")
	_, err = e.s.NewRunnerCode(e.ctx, "local")
	e.wantErr(err, ErrInvalid, "not registered")
	_, _, err = e.s.EnqueueRunnerJob(e.ctx, model.RunnerJobSpec{Key: "after", Kind: model.RunnerJobProbeVersions, PinnedRunnerID: id})
	e.wantErr(err, ErrConflict, "Runner revoked")
}

func TestProjectRunners(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	e.add("attic")

	set := func(in ...model.ProjectRunnerInput) error {
		_, err := e.s.SetProjectRunners(e.ctx, "test", "RUN", in)
		return err
	}
	e.wantErr(set(model.ProjectRunnerInput{Runner: "nobody", RepoPath: "/x"}), ErrNotFound, "nobody")
	e.wantErr(set(model.ProjectRunnerInput{Runner: "studio"}), ErrInvalid, "absolute path")
	e.wantErr(set(model.ProjectRunnerInput{Runner: "studio", RepoPath: "~/repo"}), ErrInvalid, "absolute path")
	e.wantErr(set(model.ProjectRunnerInput{Runner: "local", RepoPath: "/other"}), ErrInvalid, "repo_path")
	e.wantErr(set(model.ProjectRunnerInput{Runner: "studio", RepoPath: "/a"}, model.ProjectRunnerInput{Runner: "Studio", RepoPath: "/b"}), ErrInvalid, "twice")

	// attic has never connected: saving is allowed and the check waits for it.
	got := e.list("studio=/Users/me/repo", "local", "attic=/home/me/repo")
	if len(got) != 3 || got[0].Name != "studio" || got[1].RepoPath != e.repo || got[2].Status != model.RunnerNotConnected {
		t.Fatalf("list = %+v", got)
	}
	job := e.mustClaim(id)
	if job.Kind != model.RunnerJobRepoCheck || string(job.Payload) != `{"path":"/Users/me/repo"}` {
		t.Fatalf("job = %+v", job)
	}
	if again := e.claim(id); again != nil {
		t.Fatalf("a second job for the same runner: %+v", again)
	}
	e.must(e.s.ReportRunnerJob(e.ctx, id, job.ID, model.RunnerJobReport{ClaimToken: job.ClaimToken, Outcome: model.RunnerOutcomeSuccess,
		Result: json.RawMessage(`{"path":"/lie","ok":true,"origin_url":"git@example.com:me/repo.git","main_branch":"main"}`)}))
	got, err := e.s.ProjectRunners(e.ctx, "RUN")
	e.must(err)
	if c := got[0].Check; c == nil || !c.OK || c.Path != "/Users/me/repo" || c.MainBranch != "main" || !c.CheckedAt.Equal(e.t) {
		t.Fatalf("check = %+v", c)
	}
	if j := e.wantState(job.ID, model.RunnerJobSucceeded, ""); j.Result != nil {
		t.Fatalf("result kept: %s", j.Result)
	}

	// Another path makes the check worthless and starts a new one.
	got = e.list("studio=/Users/me/other")
	if got[0].Check != nil {
		t.Fatalf("check of the earlier path is shown: %+v", got[0].Check)
	}
	job = e.mustClaim(id)
	e.must(e.report(id, job, model.RunnerOutcomeFailure))
	got, err = e.s.ProjectRunners(e.ctx, "RUN")
	e.must(err)
	if c := got[0].Check; c == nil || c.OK || c.Error != "it broke" {
		t.Fatalf("check = %+v", c)
	}
	if got := e.list(); len(got) != 0 {
		t.Fatalf("cleared list = %+v", got)
	}
}

func TestProjectRepoPathChangeChecksLocal(t *testing.T) {
	e := newRunnerEnv(t)
	count := func() (n int) {
		t.Helper()
		e.must(e.s.db.QueryRow(`SELECT COUNT(*) FROM runner_jobs WHERE state = 'waiting'`).Scan(&n))
		return n
	}
	set := func(path string) {
		t.Helper()
		_, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{RepoPath: &path})
		e.must(err)
	}
	set(t.TempDir())
	if count() != 0 {
		t.Fatal("a project without a runner list wrote a job")
	}
	e.list("local")
	last := t.TempDir()
	set(last)
	if n := count(); n != 1 {
		t.Fatalf("%d waiting checks, want only the newest", n)
	}
	e.beat(model.LocalRunnerID)
	if j := e.mustClaim(model.LocalRunnerID); string(j.Payload) != `{"path":"`+last+`"}` {
		t.Fatalf("payload = %s", j.Payload)
	}
}

func TestLocalMergeAllowsOneRunner(t *testing.T) {
	e := newRunnerEnv(t)
	e.add("studio")
	local, pr := model.IntegrationLocalMerge, model.IntegrationPR
	update := func(v string) error {
		_, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{Integration: &v})
		return err
	}
	e.must(update(local))
	_, err := e.s.SetProjectRunners(e.ctx, "test", "RUN", []model.ProjectRunnerInput{{Runner: "local"}, {Runner: "studio", RepoPath: "/r"}})
	e.wantErr(err, ErrInvalid, "only one runner")
	e.list("studio=/r")
	e.must(update(pr))
	e.list("local", "studio=/r")
	e.wantErr(update(local), ErrInvalid, "only one runner")
}

func TestUsageRunner(t *testing.T) {
	e := newRunnerEnv(t)
	want := func(id string) {
		t.Helper()
		if got, err := e.s.UsageRunner(e.ctx); err != nil || got != id {
			t.Errorf("usage runner = %q, %v, want %q", got, err, id)
		}
	}
	a, b := e.online("a"), e.online("b")
	want(model.LocalRunnerID)
	_, err := e.s.SetDefaultRunners(e.ctx, "test", []string{"a", "b"})
	e.must(err)
	want(a)
	e.t = e.t.Add(2 * time.Minute)
	e.beat(b)
	want(b)
	// With nobody online the first one's last value is shown.
	e.t = e.t.Add(2 * time.Minute)
	want(a)
	_, err = e.s.RevokeRunner(e.ctx, "a")
	e.must(err)
	want(b)
}

func TestDefaultRunners(t *testing.T) {
	e := newRunnerEnv(t)
	e.beat(model.LocalRunnerID)
	id := e.online("studio")
	e.enqueue(model.RunnerJobSpec{Key: "a"})
	if e.claim(id) != nil {
		t.Fatal("without a default list the work belongs to local")
	}
	got, err := e.s.SetDefaultRunners(e.ctx, "test", []string{"studio", "local"})
	e.must(err)
	if names := []string{got[0].Name, got[1].Name}; !slices.Equal(names, []string{"studio", "local"}) {
		t.Fatalf("defaults = %v", names)
	}
	if e.claim(model.LocalRunnerID) != nil {
		t.Fatal("local took work while the first runner is online")
	}
	e.mustClaim(id)
	_, err = e.s.SetDefaultRunners(e.ctx, "test", []string{"local", "local"})
	e.wantErr(err, ErrInvalid, "twice")
	_, err = e.s.SetDefaultRunners(e.ctx, "test", nil)
	e.must(err)
	if got, err = e.s.DefaultRunners(e.ctx); err != nil || len(got) != 0 {
		t.Fatalf("defaults = %v, %v", got, err)
	}
}
