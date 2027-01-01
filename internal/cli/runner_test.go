package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/runner/selfupdate"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// runnerEnv is a server with a token, and the config of one machine that stays
// the same over several commands.
type runnerEnv struct {
	t      *testing.T
	st     *store.Store
	url    string
	client *client.Client
}

func newRunnerEnv(t *testing.T) *runnerEnv {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(st, server.Options{Token: "secret", RunnerLogDir: t.TempDir()}))
	t.Cleanup(func() { ts.Close(); _ = st.Close() })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MILEPOST_DATA_DIR", t.TempDir())
	t.Setenv("MILEPOST_URL", ts.URL)
	t.Setenv("MILEPOST_TOKEN", "secret")
	// No login shell and no sign-in checks of the developer's own accounts.
	t.Setenv("MILEPOST_AGENT_STUB", "1")
	return &runnerEnv{t: t, st: st, url: ts.URL, client: client.New(ts.URL, "test", "secret")}
}

func (e *runnerEnv) run(ctx context.Context, stdin string, args ...string) (string, error) {
	e.t.Helper()
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SetContext(ctx)
	err := execute(cmd)
	return out.String(), err
}

func (e *runnerEnv) must(stdin string, args ...string) string {
	e.t.Helper()
	out, err := e.run(e.t.Context(), stdin, args...)
	if err != nil {
		e.t.Fatalf("milepost %v: %v", args, err)
	}
	return out
}

func (e *runnerEnv) status(name string) string {
	e.t.Helper()
	rs, err := e.client.ListRunners(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, r := range rs {
		if r.Name == name {
			return r.Status
		}
	}
	return ""
}

func TestRunnerRegisterAndRun(t *testing.T) {
	e := newRunnerEnv(t)
	var enr model.RunnerEnrollment
	if err := json.Unmarshal([]byte(e.must("", "runner", "add", "laptop", "--json")), &enr); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(t.Context(), "\n", "runner", "register"); err == nil || !strings.Contains(err.Error(), "no code") {
		t.Errorf("an empty code: %v", err)
	}
	if _, err := e.run(t.Context(), "", "runner", "run"); err == nil || !strings.Contains(err.Error(), "runner register") {
		t.Errorf("run before register: %v", err)
	}
	out := e.must("  "+enr.Code+" \n", "runner", "register")
	r, err := config.LoadRunner()
	if err != nil || r.Name != "laptop" || r.URL != e.url || r.Token == "" {
		t.Fatalf("runner.toml = %+v, %v", r.Name, err)
	}
	if !strings.Contains(out, "registered as laptop") || strings.Contains(out, r.Token) {
		t.Errorf("register printed %q", out)
	}
	if _, err := e.run(t.Context(), enr.Code+"\n", "runner", "register"); err == nil {
		t.Error("a code was accepted twice")
	}

	// A second registration takes a new code and keeps the limits.
	r.MaxAI = 7
	if err := config.SaveRunner(r); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(e.must("", "runner", "add", "laptop", "--new-code", "--json")), &enr); err != nil {
		t.Fatal(err)
	}
	e.must(enr.Code, "runner", "register") // without a newline at the end
	if again, err := config.LoadRunner(); err != nil || again.MaxAI != 7 || again.Token == r.Token {
		t.Errorf("second registration: max_ai %d, %v", again.MaxAI, err)
	}

	job, _, err := e.st.EnqueueRunnerJob(t.Context(), model.RunnerJobSpec{Key: "k", Kind: model.RunnerJobProbeVersions, PinnedRunnerID: enr.Runner.ID})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := e.run(ctx, "", "runner", "run")
		ended <- err
	}()
	waitFor(t, "the probe", func() bool {
		j, err := e.client.GetRunnerJob(context.Background(), job.ID)
		return err == nil && j.State == model.RunnerJobSucceeded
	})
	if s := e.status("laptop"); s != model.RunnerOnline {
		t.Errorf("status = %q", s)
	}
	stop()
	if err := waitErr(t, ended); err != nil {
		t.Errorf("a normal stop returned %v", err)
	}

	if out := e.must("", "runner", "revoke", "laptop"); !strings.Contains(out, "revoked runner laptop") {
		t.Errorf("revoke printed %q", out)
	}
	if out := e.must("", "runner", "list"); strings.Contains(out, "laptop") || !strings.Contains(out, "local") {
		t.Errorf("list printed %q", out)
	}
	if _, err := e.run(t.Context(), "", "runner", "run"); err == nil || !strings.Contains(err.Error(), "register this machine again") {
		t.Errorf("run after the revocation: %v", err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %s in time", what)
		}
	}
}

func waitErr(t *testing.T, c <-chan error) error {
	t.Helper()
	select {
	case err := <-c:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not end")
		return nil
	}
}

func TestRunnerRegisterRefusesPlainHTTP(t *testing.T) {
	e := newRunnerEnv(t)
	t.Setenv("MILEPOST_URL", "http://tracker.example")
	if _, err := e.run(t.Context(), "code\n", "runner", "register"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(config.RunnerFilePath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("runner.toml: %v", err)
	}
}

func TestRunnerAddNeedsAServerToken(t *testing.T) {
	srv := newTestServer(t)
	if _, err := runCLI(t, srv, "runner", "add", "laptop"); err == nil {
		t.Error("a runner was added to a server without a token")
	}
}

func TestProjectRunners(t *testing.T) {
	e := newRunnerEnv(t)
	e.must("", "project", "create", "ABC", "--name", "Name")
	e.must("", "runner", "add", "laptop")
	if out := e.must("", "project", "show", "ABC"); strings.Contains(out, "Runners") {
		t.Errorf("an empty list is shown: %q", out)
	}
	// A typo changes nothing, the other flags of the command included.
	if _, err := e.run(t.Context(), "", "project", "update", "ABC", "--name", "Other", "--runner", "laptop"); err == nil {
		t.Error("a runner without a path was accepted")
	}
	if out := e.must("", "project", "show", "ABC"); strings.Contains(out, "Other") {
		t.Errorf("the name changed: %q", out)
	}
	home := t.TempDir()
	e.must("", "project", "update", "ABC", "--repo-path", home)
	e.must("", "project", "update", "ABC", "--runner", "laptop=/work/a=b", "--runner", "local")
	out := e.must("", "project", "show", "ABC")
	if l, s := strings.Index(out, "/work/a=b"), strings.LastIndex(out, home); l < 0 || s < l || !strings.Contains(out, "not checked yet") {
		t.Errorf("show printed %q", out)
	}
	e.must("", "project", "update", "ABC", "--name", "Other") // leaves the list alone
	var shown struct{ Runners []model.ProjectRunner }
	if err := json.Unmarshal([]byte(e.must("", "project", "show", "ABC", "--json")), &shown); err != nil || len(shown.Runners) != 2 {
		t.Errorf("json: %+v, %v", shown, err)
	}
	e.must("", "project", "update", "ABC", "--runner", "")
	if rs, err := e.client.ProjectRunners(t.Context(), "ABC"); err != nil || len(rs) != 0 {
		t.Errorf("after clearing: %+v, %v", rs, err)
	}
}

func TestParseProjectRunners(t *testing.T) {
	got, err := parseProjectRunners([]string{"a=/x", "local", "local=/y"})
	want := []model.ProjectRunnerInput{{Runner: "a", RepoPath: "/x"}, {Runner: "local"}, {Runner: "local", RepoPath: "/y"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, bad := range [][]string{{"a"}, {"a="}, {"=/x"}, {"", "a=/x"}} {
		if _, err := parseProjectRunners(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestToolsText(t *testing.T) {
	no, yes := false, true
	c := model.RunnerCapabilities{Tools: map[string]model.RunnerTool{
		"claude": {Found: true, SignedIn: &yes}, "codex": {Found: false}, "git": {Found: true}, "gh": {Found: true, SignedIn: &no}}}
	if got := toolsText(c); got != "claude, git, gh (not signed in)" {
		t.Errorf("got %q", got)
	}
}

func TestPathCheckText(t *testing.T) {
	for want, c := range map[string]*model.RunnerPathCheck{"not checked yet": nil, "ok": {OK: true}, "missing": {Error: "missing"}} {
		if got := pathCheckText(c); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// fakeQueue notes the calls of the sweep.
type fakeQueue struct {
	calls     chan string
	graceErrs int
}

func (q *fakeQueue) GraceRunners(_ context.Context, stopped time.Time) error {
	q.calls <- "grace " + stopped.Format("05")
	if q.graceErrs > 0 {
		q.graceErrs--
		return errors.New("busy")
	}
	return nil
}

func (q *fakeQueue) SweepRunnerJobs(context.Context) error {
	q.calls <- "sweep"
	return errors.New("busy")
}

func TestSweepAfterASleep(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Seconds the clock shows: at the start and at each look.
	clock := []int{0, 5, 50, 51, 55}
	n := 0
	now := func() time.Time {
		at := base.Add(time.Duration(clock[min(n, len(clock)-1)]) * time.Second)
		n++
		return at
	}
	q := &fakeQueue{calls: make(chan string), graceErrs: 1}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { sweepRunnerJobs(ctx, q, time.Millisecond, now); ended <- nil }()
	var got []string
	for range 5 {
		got = append(got, <-q.calls)
	}
	cancel()
	go func() {
		for range q.calls { //nolint:revive // lets a call that is under way end
		}
	}()
	_ = waitErr(t, ended)
	close(q.calls)
	// The grace that failed is repeated before anything is swept.
	if want := []string{"sweep", "grace 05", "grace 05", "sweep", "sweep"}; !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

// The server's own worker does the work for local, and a server that has no
// runner list writes no job of its own.
func TestStartRunners(t *testing.T) {
	e := newRunnerEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	stop, err := startRunners(t.Context(), e.st, cfg, newDetector(cfg.Refine), nil, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	waitFor(t, "heartbeat of local", func() bool { return e.status(model.LocalRunnerID) == model.RunnerOnline })
	e.must("", "project", "create", "ABC", "--name", "Name")
	e.must("", "project", "update", "ABC", "--repo-path", t.TempDir())
	if jobs, err := e.st.ListRunnerJobs(t.Context(), "", ""); err != nil || len(jobs) != 0 {
		t.Errorf("jobs = %+v, %v", jobs, err)
	}
	job, err := e.client.ProbeRunner(t.Context(), model.LocalRunnerID, model.RunnerProbeInput{Kind: model.RunnerJobProbeVersions})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the probe", func() bool {
		j, err := e.client.GetRunnerJob(context.Background(), job.ID)
		return err == nil && j.State == model.RunnerJobSucceeded
	})
}

func TestRunnerDefaultAndJobs(t *testing.T) {
	e := newRunnerEnv(t)
	e.must("", "runner", "add", "studio")
	if out := e.must("", "runner", "default"); !strings.Contains(out, "runs on the server") {
		t.Errorf("empty default printed %q", out)
	}
	out := e.must("", "runner", "default", "studio", "local")
	if a, b := strings.Index(out, "studio"), strings.Index(out, "local"); a < 0 || b < a {
		t.Errorf("default printed %q", out)
	}
	if _, err := e.run(t.Context(), "", "runner", "default", "studio", "--clear"); err == nil {
		t.Error("names and --clear were accepted together")
	}
	if again := e.must("", "runner", "default"); again != out {
		t.Errorf("default is now %q, want %q", again, out)
	}

	job, _, err := e.st.EnqueueRunnerJob(t.Context(), model.RunnerJobSpec{Key: "k/1", Kind: model.RunnerJobAIModel, Tool: "claude", Payload: model.RunnerAIPayload{Backend: "claude"}})
	if err != nil {
		t.Fatal(err)
	}
	if out := e.must("", "runner", "jobs"); !strings.Contains(out, job.ID) || !strings.Contains(out, "waiting") {
		t.Errorf("jobs printed %q", out)
	}
	if out := e.must("", "runner", "cancel", job.ID); !strings.Contains(out, "canceled") {
		t.Errorf("cancel printed %q", out)
	}
	if out := e.must("", "runner", "jobs"); strings.Contains(out, job.ID) {
		t.Errorf("an ended job is listed: %q", out)
	}
	if out := e.must("", "runner", "jobs", "--all"); !strings.Contains(out, job.ID) {
		t.Errorf("jobs --all printed %q", out)
	}
	if out := e.must("", "runner", "default", "--clear"); !strings.Contains(out, "runs on the server") {
		t.Errorf("clear printed %q", out)
	}
}

// A server with neither a CLI nor the repository refines on another machine,
// over the network and with that machine's own claude.
func TestRefineThroughARunner(t *testing.T) {
	e := newRunnerEnv(t)
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
case "$1" in --version) echo "2.0.0 (Claude Code)"; exit 0;; esac
cat >/dev/null
echo '{"type":"result","subtype":"success","is_error":false,"result":"","structured_output":{"title":"Refined title","body":"Refined body"}}'
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // a stub that has to be executable
		t.Fatal(err)
	}
	t.Setenv("MILEPOST_REFINE_CLAUDE_PATH", bin)

	var enr model.RunnerEnrollment
	if err := json.Unmarshal([]byte(e.must("", "runner", "add", "studio", "--json")), &enr); err != nil {
		t.Fatal(err)
	}
	e.must(enr.Code, "runner", "register")
	e.must("", "project", "create", "ABC", "--name", "Name")
	e.must("", "project", "update", "ABC", "--runner", "studio="+repo)
	e.must("", "task", "create", "-p", "ABC", "rough")

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := e.run(ctx, "", "runner", "run")
		ended <- err
	}()
	waitFor(t, "the runner", func() bool { return e.status("studio") == model.RunnerOnline })

	light := ""
	m := refine.NewManager(e.st, nil, refine.Config{Language: "English", LightModel: &light}, "claude was not found")
	defer m.Close()
	id, _ := model.ParseDisplayID("ABC-1")
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	var got *model.TaskDetail
	waitFor(t, "the refinement", func() bool {
		var err error
		got, err = e.st.GetTask(context.Background(), id)
		return err == nil && len(got.Refinements) > 0 && got.Refinements[0].State != model.RefinementRunning
	})
	if r := got.Refinements[0]; r.State != model.RefinementSucceeded {
		t.Errorf("refinement = %+v, comments = %+v", r, got.Comments)
	}
	stop()
	if err := waitErr(t, ended); err != nil {
		t.Errorf("runner run: %v", err)
	}
}

func TestRunnerCheck(t *testing.T) {
	e := newRunnerEnv(t)
	if _, err := e.run(t.Context(), "", "runner", "check"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "runner register") {
		t.Errorf("without a registration: %v, code %d", err, ExitCode(err))
	}
	var enr model.RunnerEnrollment
	if err := json.Unmarshal([]byte(e.must("", "runner", "add", "laptop", "--json")), &enr); err != nil {
		t.Fatal(err)
	}
	e.must(enr.Code+"\n", "runner", "register")
	if out := e.must("", "runner", "check"); !strings.Contains(out, "can run as laptop") {
		t.Errorf("printed %q", out)
	}
	if e.status("laptop") == model.RunnerOnline {
		t.Error("the check looks like a running runner")
	}
	r, err := config.LoadRunner()
	if err != nil {
		t.Fatal(err)
	}
	r.URL = "http://127.0.0.1:1"
	if err := config.SaveRunner(r); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(t.Context(), "", "runner", "check"); ExitCode(err) != selfupdate.ExitUnreachable {
		t.Errorf("with the server down: %v, code %d", err, ExitCode(err))
	}
	if ExitCode(nil) != 0 {
		t.Error("success has an exit code")
	}
}
