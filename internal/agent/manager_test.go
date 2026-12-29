package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/agent/stubclaude/stubbin"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// stubPath is the stub claude, built without -race by TestMain (see package
// stubbin for why it is not a copy of the test binary).
var stubPath string

// stubClaudeEnv is the environment of the stub claude.
func stubClaudeEnv() []string {
	return os.Environ()
}

// Tests in this package run in parallel, also those that start git or a stub
// claude. They used to stay serial: under `go test -race` on macOS with Go 1.26
// releases before 1.26.10, a fork from a busy, race-instrumented process
// sometimes crashed the child with SIGSEGV before it exec'd ("git: signal:
// segmentation fault", "claude exited with code -1", a repository that "has
// no commits"). With Go 1.26.10 on darwin/arm64 it did not happen once in ten
// package runs (four with -count=1, two with -count=3) with every test
// parallel, envSlots raised from 3 up to 32 for the check, and load averages
// of 6 to 35 from other sessions. If those symptoms come back, check the Go version first.
// The few tests without t.Parallel change process-wide state (t.Setenv or
// pickName).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fuda-agent-stub-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if stubPath, err = stubbin.Build(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Git identity and config isolation for every test. Set once here because
	// t.Setenv would keep a test from running in parallel.
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_SYSTEM": os.DevNull,
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"MILEPOST_PREVIEW_ORIGIN": "",
	} {
		_ = os.Setenv(k, v)
	}
	code := storetest.Main(m.Run)
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

const testToken = "secret"

type startEnv struct {
	st   *store.Store
	m    *agent.Manager
	repo string
	root string
	// handler is the API over m, for tests that look at HTTP bodies.
	handler http.Handler
}

// newStartEnv builds a manager over a real git repository and a project MOD
// with task MOD-1. The spawner runs host.Run in a goroutine against a server
// built from server.New, with the stub claude.
func newStartEnv(t *testing.T, startWait time.Duration, tune func(*agent.ManagerConfig), spawn func(serverURL func() string) agent.Spawner) *startEnv {
	t.Helper()
	// Each env owns its database, repository and server, and building one spawns
	// real processes, so tests overlap instead of queueing: the package's run
	// time then scales with the cores, not with the number of tests.
	t.Parallel()
	// Not every core: past a few overlapping envs the spawning and git work turns
	// into system time and the package gets no faster (measured, 3 vs 10).
	envSlots <- struct{}{}
	t.Cleanup(func() { <-envSlots })
	return newSerialStartEnv(t, startWait, tune, spawn)
}

// envSlots caps how many parallel envs exist at once.
var envSlots = make(chan struct{}, 3)

// newSerialStartEnv is newStartEnv for a test that cannot run in parallel
// (one that calls t.Setenv).
func newSerialStartEnv(t *testing.T, startWait time.Duration, tune func(*agent.ManagerConfig), spawn func(serverURL func() string) agent.Spawner) *startEnv {
	t.Helper()
	ctx := t.Context()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	e := &startEnv{st: st, repo: t.TempDir(), root: t.TempDir()}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", e.repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(e.repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "init")

	// ts is registered for cleanup before the spawner, so hosts (which hold
	// long polls open) are stopped first when the test ends.
	var handler http.Handler
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	// Starting a race-instrumented test binary can be delayed substantially by
	// unrelated machine load. Keep the production reachability deadline under
	// test elsewhere while giving integration hosts time to start.
	cfg := agent.ManagerConfig{Queue: agent.NewQueueWithAckTimeout(time.Minute), Worktrees: agent.Worktrees{Root: e.root}, StartWait: startWait}
	if tune != nil {
		tune(&cfg)
	}
	if spawn != nil {
		cfg.Spawn = spawn(func() string { return ts.URL })
	}
	e.m = agent.NewManager(st, cfg)
	handler = server.New(st, server.Options{Version: "test", Token: testToken, Agent: e.m})
	e.handler = handler

	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &e.repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	return e
}

// setGit replaces the git the test's worktrees run.
func setGit(c *agent.ManagerConfig, git func(ctx context.Context, dir string, args ...string) (string, error)) {
	w := c.Worktrees.(agent.Worktrees)
	w.Git = git
	c.Worktrees = w
}

// hostSpawner runs host.Run in a goroutine, as the real spawner runs the host
// process. The hosts are stopped and waited for when the test ends.
func hostSpawner(t *testing.T) func(serverURL func() string) agent.Spawner {
	exe := stubPath
	codexStub := writeCodexStub(t)
	return func(serverURL func() string) agent.Spawner {
		var wg sync.WaitGroup
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(func() { cancel(); wg.Wait() })
		return func(sessionID string) (agent.HostProcess, error) {
			c := client.New(serverURL(), "milepost-agent-host", testToken)
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = host.Run(ctx, host.Config{
					SessionID:   sessionID,
					Client:      c,
					ClaudeArgv:  []string{exe, "--init-after-first-message"},
					CodexArgv:   []string{codexStub},
					Env:         stubClaudeEnv(),
					IdleTimeout: time.Minute,
				})
			}()
			return agent.HostProcess{}, nil
		}
	}
}

// writeCodexStub writes a stand-in for `codex app-server` that answers the
// handshake of codex.Wrap, so Start sees a system/init. Without it host.Run
// falls back to the real codex, which fails where ~/.codex is not writable or
// codex is not installed. The request IDs are fixed by the bridge: initialize
// is 1 and thread/start is 2, with the "initialized" notification between.
func writeCodexStub(t *testing.T) string {
	t.Helper()
	script := `#!/bin/sh
read -r _
echo '{"id":1,"result":{"userAgent":"stub"}}'
read -r _
read -r _
echo '{"id":2,"result":{"thread":{"id":"th-stub"},"model":"gpt-stub","cwd":"/w"}}'
cat >/dev/null
`
	path := filepath.Join(t.TempDir(), "codex-stub")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func startTask(t *testing.T, e *startEnv, in agent.StartInput) (*model.AgentSession, error) {
	t.Helper()
	id, _ := model.ParseDisplayID("MOD-1")
	return e.m.Start(t.Context(), "tester", id, in)
}

func TestStartWaitsForInit(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello", Model: "opus", Effort: "high", PermissionMode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if a.State == model.AgentFailed {
		t.Errorf("state = %s", a.State)
	}
	evs, err := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sawInit bool
	for _, ev := range evs {
		sawInit = sawInit || ev.Type == "system/init"
	}
	if !sawInit {
		t.Errorf("Start returned before system/init was stored: %d events", len(evs))
	}
	if fi, err := os.Stat(a.WorktreePath); err != nil || !fi.IsDir() {
		t.Errorf("worktree %s: %v", a.WorktreePath, err)
	}
	if !strings.HasPrefix(a.WorktreePath, filepath.Join(e.root, "mod")+string(filepath.Separator)) {
		t.Errorf("worktree %s is not under %s/mod", a.WorktreePath, e.root)
	}
	if a.Model != "opus" || filepath.Base(a.WorktreePath) != "mod-1" || a.Branch == "" || strings.Contains(a.Branch, "mod-1") {
		t.Errorf("session = %+v", a)
	}
}

func TestStartFailureRemovesWorktree(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	_, err := startTask(t, e, agent.StartInput{Prompt: "STUB-FAIL please"})
	if !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v, want ErrStartFailed", err)
	}
	sessions, err := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	s := sessions[0]
	if s.State != model.AgentFailed || s.StateDetail == "" {
		t.Errorf("state = %s, detail = %q", s.State, s.StateDetail)
	}
	if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("worktree %s remains: %v", s.WorktreePath, err)
	}
	// A failed session does not block the next start.
	if _, err := startTask(t, e, agent.StartInput{Prompt: "again"}); err != nil {
		t.Errorf("second Start = %v", err)
	}
}

func TestStartSignInFailureSchedulesRestart(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	for i := 0; i < 2; i++ {
		if _, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SIGNIN please"}); !errors.Is(err, agent.ErrStartFailed) {
			t.Fatalf("Start %d = %v, want ErrStartFailed", i, err)
		}
	}
	sessions, err := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	// The newer start cleared the older one's retry, and the newer one keeps its own.
	newest, older := sessions[0], sessions[1]
	if newest.ResumeAt == nil || newest.ResumeKind != model.ResumeKindSignIn || older.ResumeAt != nil {
		t.Errorf("newest resume = %v/%q, older = %v", newest.ResumeAt, newest.ResumeKind, older.ResumeAt)
	}
	due, err := e.st.DueAgentResumes(t.Context(), time.Now().Add(time.Hour))
	if err != nil || len(due) != 1 || due[0].SessionID != newest.ID || !due[0].Restart {
		t.Errorf("due = %+v, %v, want only the newest as a restart", due, err)
	}
	in, err := e.st.AgentRestartInput(t.Context(), newest.ID)
	if err != nil || in.Prompt != "STUB-SIGNIN please" || in.Runner != "" {
		t.Errorf("restart input = %+v, %v", in, err)
	}
}

// The server's own machine starts without a plan, so the choice of it has to be
// kept with the session.
func TestStartSignInFailureKeepsTheChosenLocalRunner(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	in := agent.StartInput{Prompt: "STUB-SIGNIN please", Runner: model.LocalRunnerID}
	if _, err := startTask(t, e, in); !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v, want ErrStartFailed", err)
	}
	sessions, err := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	got, err := e.st.AgentRestartInput(t.Context(), sessions[0].ID)
	if err != nil || got.Runner != model.LocalRunnerID {
		t.Errorf("restart input = %+v, %v, want the local runner", got, err)
	}
}

func TestStartOtherFailureSchedulesNothing(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	if _, err := startTask(t, e, agent.StartInput{Prompt: "STUB-FAIL please"}); !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v", err)
	}
	sessions, _ := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if len(sessions) != 1 || sessions[0].ResumeAt != nil {
		t.Errorf("sessions = %+v, want no resume", sessions)
	}
}

func TestStartSignInFailureWithAutoResumeOffSchedulesNothing(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	if err := e.st.SetAgentAutoResume(t.Context(), "tester", false); err != nil {
		t.Fatal(err)
	}
	if _, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SIGNIN please"}); !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v", err)
	}
	if err := e.st.SetAgentAutoResume(t.Context(), "tester", true); err != nil {
		t.Fatal(err)
	}
	due, _ := e.st.DueAgentResumes(t.Context(), time.Now().Add(time.Hour))
	if len(due) != 0 {
		t.Errorf("due = %+v, want none", due)
	}
}

func TestStartTimesOutWithoutHost(t *testing.T) {
	e := newStartEnv(t, 100*time.Millisecond, nil, func(func() string) agent.Spawner {
		return func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }
	})
	_, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if !errors.Is(err, agent.ErrStartFailed) || !strings.Contains(err.Error(), "did not start within") {
		t.Fatalf("Start = %v", err)
	}
}

func TestStartRejectsBadInput(t *testing.T) {
	e := newStartEnvWithHosts(t, time.Second)
	for name, in := range map[string]agent.StartInput{
		"blank prompt": {Prompt: "  "},
		"bad mode":     {Prompt: "x", PermissionMode: "yolo"},
		"bad backend":  {Prompt: "x", Backend: "gemini"},
		// Codex has its own choices: Claude's are refused.
		"codex with claude model":  {Prompt: "x", Backend: "codex", Model: "opus"},
		"codex with claude mode":   {Prompt: "x", Backend: "codex", PermissionMode: "auto"},
		"codex with claude effort": {Prompt: "x", Backend: "codex", Effort: "bogus"},
	} {
		if _, err := startTask(t, e, in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: Start = %v, want ErrInvalid", name, err)
		}
	}
}

func TestStartCodexStoresBackend(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello", Backend: "codex", Model: "gpt-5.5", PermissionMode: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Backend != model.AgentBackendCodex {
		t.Errorf("backend = %q", a.Backend)
	}
}

func TestStartMovesTaskAndComments(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello", Model: "opus"})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusCategory != model.CategoryInProgress {
		t.Errorf("status = %s (%s)", d.StatusName, d.StatusCategory)
	}
	want := "Started agent session `" + a.ID + "` (opus / default / default), worktree `" + a.WorktreePath + "`, branch `" + a.Branch + "`."
	if len(d.Comments) != 1 || d.Comments[0].Body != want {
		t.Errorf("comments = %+v, want %q", d.Comments, want)
	}
}

func TestStartScheduleTriggerComment(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.m.Start(t.Context(), "milepost-auto-start", id, agent.StartInput{Prompt: "x", Trigger: model.AgentTriggerSchedule})
	if err != nil {
		t.Fatal(err)
	}
	if a.Trigger != model.AgentTriggerSchedule {
		t.Errorf("trigger = %q", a.Trigger)
	}
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) != 1 || !strings.HasPrefix(d.Comments[0].Body, "Auto-started agent session `") {
		t.Errorf("comments = %+v", d.Comments)
	}
}

// A start outside the auto start hours says which prerequisite caused it.
func TestStartReleasedByComment(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.m.Start(t.Context(), "milepost-auto-start", id, agent.StartInput{
		Prompt: "x", Trigger: model.AgentTriggerSchedule, ReleasedBy: "MOD-9"}); err != nil {
		t.Fatal(err)
	}
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := " Started outside the auto start hours because its prerequisite MOD-9 was closed."
	if len(d.Comments) != 1 || !strings.HasSuffix(d.Comments[0].Body, want) {
		t.Errorf("comments = %+v, want the suffix %q", d.Comments, want)
	}
}

func taskID(t *testing.T, e *startEnv) string {
	t.Helper()
	id, _ := model.ParseDisplayID("MOD-1")
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.ID
}

// newStartEnvWithHosts is newStartEnv with the host-running spawner.
func newStartEnvWithHosts(t *testing.T, startWait time.Duration) *startEnv {
	t.Helper()
	return newStartEnv(t, startWait, nil, hostSpawner(t))
}

func TestStartFailureForceRemovesDirtyWorktree(t *testing.T) {
	var e *startEnv
	e = newStartEnv(t, 100*time.Millisecond, nil, func(func() string) agent.Spawner {
		// A claude that wrote a file before dying leaves the tree dirty.
		return func(sessionID string) (agent.HostProcess, error) {
			a, err := e.st.GetAgentSession(context.Background(), sessionID)
			if err != nil {
				return agent.HostProcess{}, err
			}
			return agent.HostProcess{}, os.WriteFile(filepath.Join(a.WorktreePath, "scratch.txt"), []byte("x"), 0o644)
		}
	})
	_, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v", err)
	}
	sessions, err := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	s := sessions[0]
	if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("worktree %s remains: %v", s.WorktreePath, err)
	}
	out, _ := exec.Command("git", "-C", e.repo, "branch", "--list", s.Branch).Output()
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("branch %s remains", s.Branch)
	}
}

// fakeHost is a spawner whose host has a pid and a Done channel the test
// controls, and a kill function that records signals.
type fakeHost struct {
	mu      sync.Mutex
	signals []syscall.Signal
	done    chan struct{}
}

func (f *fakeHost) kill(_ int, sig syscall.Signal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signals = append(f.signals, sig)
}

func (f *fakeHost) got() []syscall.Signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]syscall.Signal(nil), f.signals...)
}

func TestStartFailureWaitsForHostExit(t *testing.T) {
	f := &fakeHost{done: make(chan struct{})}
	var e *startEnv
	var path string
	var existedAtExit atomic.Bool
	e = newStartEnv(t, 100*time.Millisecond, func(c *agent.ManagerConfig) { c.Kill = f.kill },
		func(func() string) agent.Spawner {
			return func(sessionID string) (agent.HostProcess, error) {
				a, err := e.st.GetAgentSession(context.Background(), sessionID)
				if err != nil {
					return agent.HostProcess{}, err
				}
				path = a.WorktreePath
				// The host dies a while after SIGTERM, writing into the tree
				// until then.
				go func() {
					for len(f.got()) == 0 {
						time.Sleep(5 * time.Millisecond)
					}
					time.Sleep(200 * time.Millisecond)
					_, err := os.Stat(path)
					existedAtExit.Store(err == nil)
					close(f.done)
				}()
				return agent.HostProcess{PID: 4242, Done: f.done}, nil
			}
		})
	if _, err := startTask(t, e, agent.StartInput{Prompt: "hello"}); !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v", err)
	}
	if sig := f.got(); len(sig) != 1 || sig[0] != syscall.SIGTERM {
		t.Errorf("signals = %v, want one SIGTERM", sig)
	}
	if !existedAtExit.Load() {
		t.Error("the worktree was removed before the host exited")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("worktree remains: %v", err)
	}
}

func TestStartFailureSkipsKillForExitedHost(t *testing.T) {
	f := &fakeHost{done: make(chan struct{})}
	close(f.done)
	e := newStartEnv(t, 100*time.Millisecond, func(c *agent.ManagerConfig) { c.Kill = f.kill },
		func(func() string) agent.Spawner {
			return func(string) (agent.HostProcess, error) { return agent.HostProcess{PID: 4242, Done: f.done}, nil }
		})
	if _, err := startTask(t, e, agent.StartInput{Prompt: "hello"}); !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v", err)
	}
	if sig := f.got(); len(sig) != 0 {
		t.Errorf("signals sent to an exited host: %v", sig)
	}
}

func TestStopGraceExceedsHostGrace(t *testing.T) {
	t.Parallel()
	// A host gets host.StopGrace to stop claude; killing it earlier orphans
	// claude's process group.
	if agent.DefaultStopGrace <= host.StopGrace {
		t.Errorf("DefaultStopGrace %v must exceed host.StopGrace %v", agent.DefaultStopGrace, host.StopGrace)
	}
}

func TestStartFailureKeepsWorktreeWhenHostWillNotDie(t *testing.T) {
	f := &fakeHost{done: make(chan struct{})} // never closed
	e := newStartEnv(t, 100*time.Millisecond, func(c *agent.ManagerConfig) { c.Kill = f.kill; c.StopGrace = 20 * time.Millisecond },
		func(func() string) agent.Spawner {
			return func(string) (agent.HostProcess, error) { return agent.HostProcess{PID: 4242, Done: f.done}, nil }
		})
	if _, err := startTask(t, e, agent.StartInput{Prompt: "hello"}); !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("Start = %v", err)
	}
	if sig := f.got(); len(sig) != 2 || sig[0] != syscall.SIGTERM || sig[1] != syscall.SIGKILL {
		t.Errorf("signals = %v", sig)
	}
	sessions, err := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	s := sessions[0]
	if _, err := os.Stat(s.WorktreePath); err != nil {
		t.Errorf("worktree was removed under a live host: %v", err)
	}
	if s.State != model.AgentFailed || !strings.Contains(s.StateDetail, "worktree was kept") {
		t.Errorf("state = %s, detail = %q", s.State, s.StateDetail)
	}
}

// waitFor polls cond until it holds or the test times out.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *startEnv) state(t *testing.T, sid string) model.AgentState {
	t.Helper()
	a, err := e.st.GetAgentSession(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	return a.State
}

func (e *startEnv) hasEvent(t *testing.T, sid, contains string) bool {
	t.Helper()
	evs, err := e.st.AgentEvents(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if strings.Contains(string(ev.Payload), contains) {
			return true
		}
	}
	return false
}

// startIdle starts a session and waits until its first turn ended and its
// host stopped, so the next message must resume the conversation.
func startStopped(t *testing.T, e *startEnv) *model.AgentSession {
	t.Helper()
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	e.m.Stop(a.ID)
	waitFor(t, "stopped", func() bool { return e.state(t, a.ID) == model.AgentStopped })
	return a
}

func TestSendResumesStoppedSession(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	if err := e.m.Send(t.Context(), a.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
}

// A directory left at the worktree path that git no longer lists (for example
// only an untracked .remember/ that a hook wrote after the removal) is not
// refused with "already exists": the worktree is recreated there.
func TestSendContinuesFinishedSessionWithUnregisteredDir(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	ctx := t.Context()
	if err := (agent.Worktrees{Root: e.root}).Remove(ctx, e.repo, a.WorktreePath, a.Branch, false); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.WorktreePath+"/.remember", 0o755); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(ctx, "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}

	if err := e.m.Send(ctx, a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreePath != a.WorktreePath || got.Branch != a.Branch+"-2" || got.State == model.AgentFinished || got.FinishedAt != nil {
		t.Errorf("session = %+v, was %+v", got, a)
	}
	if _, err := os.Stat(a.WorktreePath + "/.git"); err != nil {
		t.Errorf("no worktree at the path: %v", err)
	}
	if _, err := os.Stat(a.WorktreePath + "/.remember"); err != nil {
		t.Errorf(".remember not moved into the worktree: %v", err)
	}
}

// A stopped session whose directory the owner deleted by hand gets its
// worktree back on the same branch, so the committed work is still there.
func TestSendRestoresStoppedSessionWithRemovedWorktree(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	ctx := t.Context()
	if err := os.RemoveAll(a.WorktreePath); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(ctx, a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreePath != a.WorktreePath || got.Branch != a.Branch || got.BaseCommit != a.BaseCommit {
		t.Errorf("session = %+v, was %+v", got, a)
	}
	if _, err := os.Stat(a.WorktreePath + "/.git"); err != nil {
		t.Errorf("no worktree at the path: %v", err)
	}
	evs, err := e.st.AgentEvents(ctx, a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		found = found || ev.Type == "host/worktree"
	}
	if !found {
		t.Error("no host/worktree event")
	}
}

// With the branch gone too, the worktree is made on a new branch as after finish.
func TestSendRecreatesStoppedSessionWithoutBranch(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	ctx := t.Context()
	if err := (agent.Worktrees{Root: e.root}).Remove(ctx, e.repo, a.WorktreePath, a.Branch, true); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(ctx, a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreePath != a.WorktreePath || got.Branch != a.Branch+"-2" {
		t.Errorf("session = %+v, was %+v", got, a)
	}
}

func TestSendContinuesFinishedSession(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	ctx := t.Context()
	if err := (agent.Worktrees{Root: e.root}).Remove(ctx, e.repo, a.WorktreePath, a.Branch, false); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(ctx, "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t, a.ID); got != model.AgentFinished {
		t.Fatalf("state = %s", got)
	}
	before, _ := e.st.GetTask(ctx, id)

	if err := e.m.Send(ctx, a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreePath != a.WorktreePath || got.Branch != a.Branch+"-2" || got.State == model.AgentFinished || got.FinishedAt != nil {
		t.Errorf("session = %+v, was %+v", got, a)
	}
	if fi, err := os.Stat(got.WorktreePath); err != nil || !fi.IsDir() {
		t.Errorf("worktree %s: %v", got.WorktreePath, err)
	}
	after, _ := e.st.GetTask(ctx, id)
	if after.StatusName != before.StatusName {
		t.Errorf("status %s -> %s", before.StatusName, after.StatusName)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
}

// The auto resumer must not bring back a session the owner finished after the
// resume was claimed, while the owner's own Send still continues it (above).
func TestSendAutoResumeRefusesFinishedSession(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(ctx, "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}
	err := e.m.SendAutoResume(ctx, a.ID, "continue", nil)
	if !errors.Is(err, agent.ErrFinishedNotResumed) {
		t.Fatalf("err = %v, want ErrFinishedNotResumed", err)
	}
	got, err := e.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AgentFinished || got.FinishedAt == nil {
		t.Errorf("session = %s, finished_at %v, want it still finished", got.State, got.FinishedAt)
	}
}

// requestID waits for the stub's can_use_tool request and returns its id.
func requestID(t *testing.T, e *startEnv, sid string) string {
	t.Helper()
	var id string
	waitFor(t, "permission request", func() bool {
		evs, _ := e.st.AgentEvents(context.Background(), sid, 0, 0)
		for _, ev := range evs {
			if ev.Source == "claude" && ev.Type == "control_request/can_use_tool" {
				var p struct {
					RequestID string `json:"request_id"`
				}
				_ = json.Unmarshal(ev.Payload, &p)
				id = p.RequestID
			}
		}
		return id != ""
	})
	return id
}

func TestAnswerTwiceConflicts(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-APPROVE"})
	if err != nil {
		t.Fatal(err)
	}
	rid := requestID(t, e, a.ID)
	if err := e.m.Answer(t.Context(), a.ID, rid, stream.Answer{Behavior: "allow"}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Answer(t.Context(), a.ID, rid, stream.Answer{Behavior: "deny", Message: "no"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second Answer = %v, want ErrConflict", err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	n := 0
	for _, ev := range evs {
		if ev.Source == "owner" && ev.Type == "control_response" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("control_response events = %d, want 1", n)
	}
}

func TestAnswerReusedRequestIDAfterResume(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-APPROVE"})
	if err != nil {
		t.Fatal(err)
	}
	rid := requestID(t, e, a.ID)
	if err := e.m.Answer(t.Context(), a.ID, rid, stream.Answer{Behavior: "allow"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	// A request event that re-uses the ID, as a resumed claude would send.
	reuse := fmt.Sprintf(`{"type":"control_request","request_id":%q,"request":{"subtype":"can_use_tool","tool_name":"Write","input":{}}}`, rid)
	evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if _, err := e.st.AppendAgentEvents(t.Context(), a.ID, []model.AgentEvent{
		{Seq: evs[len(evs)-1].Seq + 1, Source: "claude", Type: "control_request/can_use_tool", Payload: json.RawMessage(reuse)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Answer(t.Context(), a.ID, rid, stream.Answer{Behavior: "allow"}); err != nil {
		t.Fatalf("answer to the re-used ID = %v, want nil", err)
	}
	if err := e.m.Answer(t.Context(), a.ID, rid, stream.Answer{Behavior: "allow"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second answer = %v, want ErrConflict", err)
	}
}

func TestInterruptEndsTurn(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	if err := e.m.Interrupt(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if !e.hasEvent(t, a.ID, "error_during_execution") {
		t.Error("the turn did not end with error_during_execution")
	}
}

func TestInterruptClearsResume(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	rejected := fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d,"rateLimitType":"five_hour"}}`,
		time.Now().Add(time.Hour).Unix())
	if _, err := e.st.AppendAgentEvents(t.Context(), a.ID, []model.AgentEvent{
		{Seq: evs[len(evs)-1].Seq + 1, Source: "claude", Type: "rate_limit_event", Payload: json.RawMessage(rejected)},
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.ResumeAt == nil {
		t.Fatal("resume_at is nil after the rejection, want it set")
	}
	if err := e.m.Interrupt(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.ResumeAt != nil {
		t.Fatalf("resume_at = %v after Interrupt, want nil", got.ResumeAt)
	}
}

func TestStubLimitSetsResumeAt(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-LIMIT"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle after the limit", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	waitFor(t, "resume_at", func() bool {
		got, _ := e.st.GetAgentSession(t.Context(), a.ID)
		return got.ResumeAt != nil
	})
	got, _ := e.st.GetAgentSession(t.Context(), a.ID)
	if d := time.Until(*got.ResumeAt); d < 62*time.Minute || d > 64*time.Minute {
		t.Fatalf("resume_at is in %v, want about 63m", d)
	}
}

func TestSweepMarksVanishedHosts(t *testing.T) {
	// The manager started long ago, so the restart grace is over.
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) { c.StartedAt = time.Now().Add(-time.Hour) }, nil)
	ctx := t.Context()
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "y"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "z"}); err != nil {
		t.Fatal(err)
	}
	mk := func(display string, state model.AgentState, seen time.Duration) string {
		id, _ := model.ParseDisplayID(display)
		a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
			ConversationID: newUUID(display), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-seen)
		if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &at}); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	running := mk("MOD-1", model.AgentRunning, 2*time.Minute)
	idle := mk("MOD-2", model.AgentIdle, 2*time.Minute)
	fresh := mk("MOD-3", model.AgentRunning, 5*time.Second)

	if err := e.m.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := e.st.GetAgentSession(ctx, running)
	if a.State != model.AgentFailed || a.StateDetail != "The agent process ended unexpectedly" {
		t.Errorf("running -> %s %q", a.State, a.StateDetail)
	}
	if got := e.state(t, idle); got != model.AgentStopped {
		t.Errorf("idle -> %s", got)
	}
	if got := e.state(t, fresh); got != model.AgentRunning {
		t.Errorf("fresh -> %s", got)
	}
}

func TestSweepForgetsAnswersOfEndedSessions(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-APPROVE"})
	if err != nil {
		t.Fatal(err)
	}
	rid := requestID(t, e, a.ID)
	if err := e.m.Answer(t.Context(), a.ID, rid, stream.Answer{Behavior: "allow"}); err != nil {
		t.Fatal(err)
	}
	if n := e.m.AnsweringCount(a.ID); n != 1 {
		t.Fatalf("answering entries = %d, want 1 while the session lives", n)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	stopped := model.AgentStopped
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.m.AnsweringCount(a.ID); n != 0 {
		t.Errorf("answering entries after the session ended = %d, want 0", n)
	}
}

func newUUID(seed string) string {
	return "00000000-0000-4000-8000-" + fmt.Sprintf("%012s", strings.ReplaceAll(seed, "MOD-", ""))
}

func TestSweepSparesHostsRightAfterRestart(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	// The host last polled before the server went down for several minutes.
	state, old := model.AgentRunning, time.Now().Add(-10*time.Minute)
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &old}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t, a.ID); got != model.AgentRunning {
		t.Errorf("state = %s, want running (the host gets time to poll again)", got)
	}
}

func TestResumeSpawnsDespiteRecycledPid(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.StartedAt = time.Now().Add(-time.Hour) },
		func(u func() string) agent.Spawner {
			inner := hostSpawner(t)(u)
			return func(sid string) (agent.HostProcess, error) { spawned.Add(1); return inner(sid) }
		})
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: e.repo, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	// The recorded pid now belongs to an unrelated live process (this one).
	state, old, pid := model.AgentFailed, time.Now().Add(-10*time.Minute), os.Getpid()
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &old, HostPID: &pid}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(ctx, a.ID, "hi", nil); err != nil {
		t.Fatal(err)
	}
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
}

func TestConcurrentSendsDuringResume(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, func(u func() string) agent.Spawner {
		inner := hostSpawner(t)(u)
		return func(sid string) (agent.HostProcess, error) { spawned.Add(1); return inner(sid) }
	})
	a := startStopped(t, e)
	spawned.Store(0)
	errs := make(chan error, 2)
	for _, text := range []string{"one", "two"} {
		go func() { errs <- e.m.Send(t.Context(), a.ID, text, nil) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("Send = %v", err)
		}
	}
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
}

func TestRemoveOldFiles(t *testing.T) {
	logDir := t.TempDir()
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.LogDir = logDir
		c.LogRetention = time.Hour
	}, nil)
	ctx := t.Context()
	for _, title := range []string{"y", "z", "w"} {
		if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	mk := func(display string, state model.AgentState, finished *time.Time) string {
		id, _ := model.ParseDisplayID(display)
		a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
			ConversationID: newUUID(display), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, FinishedAt: finished}); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	recent := time.Now().Add(-10 * time.Minute)
	finishedOld := mk("MOD-1", model.AgentFinished, &old)
	finishedNew := mk("MOD-2", model.AgentFinished, &recent)
	running := mk("MOD-3", model.AgentRunning, nil)
	failed := mk("MOD-4", model.AgentFailed, nil)
	const orphanOld, orphanNew = "01ORPHANOLD", "01ORPHANNEW"

	write := func(name string, mtime time.Time) string {
		p := filepath.Join(logDir, name)
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var gone, kept []string
	for _, id := range []string{finishedOld, orphanOld} {
		for _, ext := range []string{".jsonl", ".jsonl.tmp", ".log"} {
			gone = append(gone, write(id+ext, old))
		}
	}
	for _, id := range []string{finishedNew, running, failed} {
		for _, ext := range []string{".jsonl", ".log"} {
			kept = append(kept, write(id+ext, old))
		}
	}
	kept = append(kept, write(orphanNew+".log", time.Now()), write("notes.txt", old))

	if err := e.m.RemoveOldFiles(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range gone {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s not removed: %v", filepath.Base(p), err)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed: %v", filepath.Base(p), err)
		}
	}
}

func TestAbandonStartRemovesEverythingAndFreesTheTask(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.m.Start(t.Context(), "milepost-auto-start", id, agent.StartInput{Prompt: "x", Trigger: model.AgentTriggerSchedule})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.WorktreePath); err != nil {
		t.Fatal(err)
	}

	if err := e.m.AbandonStart(t.Context(), "milepost-auto-start", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree still there: %v", err)
	}
	if _, err := e.st.GetAgentSession(t.Context(), a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session err = %v, want ErrNotFound", err)
	}
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) != 0 || len(d.Branches) != 0 || len(d.AgentSessions) != 0 {
		t.Errorf("comments = %+v, branches = %+v, sessions = %+v", d.Comments, d.Branches, d.AgentSessions)
	}
	// The task starts again, as the scheduler does on the next backend.
	if _, err := e.m.Start(t.Context(), "milepost-auto-start", id, agent.StartInput{Prompt: "x", Trigger: model.AgentTriggerSchedule}); err != nil {
		t.Fatalf("second start: %v", err)
	}
}

func TestAbandonStartRefusesAManualSession(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.AbandonStart(t.Context(), "milepost-auto-start", a.ID); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
	if _, err := os.Stat(a.WorktreePath); err != nil {
		t.Errorf("worktree was touched: %v", err)
	}
}

// The wait for the host's ack starts when the server spawns it, so a send that
// resumed a session must outlast the normal wait while the host starts up.
func TestSendAfterResumeWaitsForSlowHost(t *testing.T) {
	q := agent.NewQueueWithAckTimeout(100 * time.Millisecond)
	e := newStartEnv(t, 2*time.Second, func(c *agent.ManagerConfig) { c.Queue = q },
		func(func() string) agent.Spawner {
			// A host that is slow to start: it never talks to the server here.
			return func(string) (agent.HostProcess, error) { return agent.HostProcess{Done: make(chan struct{})}, nil }
		})
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: e.repo, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	state, old := model.AgentStopped, time.Now().Add(-10*time.Minute)
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &old}); err != nil {
		t.Fatal(err)
	}

	errc := make(chan error, 1)
	go func() { errc <- e.m.Send(ctx, a.ID, "hi", nil) }()
	// Poll past the normal 100ms wait, as a host that finished starting late would.
	time.Sleep(400 * time.Millisecond)
	got := q.Poll(ctx, a.ID, time.Second)
	if len(got) != 1 || !q.Ack(a.ID, got[0].ID) {
		t.Fatalf("poll = %+v", got)
	}
	if err := <-errc; err != nil {
		t.Fatalf("Send = %v", err)
	}
}

// The poll of a host that exited can still be open on the server when the next
// host starts. A message sent then is for the next host.
func TestSendAfterResumeIsNotTakenByTheOldHostsPoll(t *testing.T) {
	e := newStartEnv(t, 2*time.Second, nil, func(func() string) agent.Spawner {
		return func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }
	})
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: e.repo, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	old := make(chan []agent.Command, 1)
	go func() {
		cmds, _ := e.m.PollCommands(ctx, a.ID, 10*time.Second)
		old <- cmds
	}()
	waitFor(t, "the old host's poll", func() bool {
		s, err := e.st.GetAgentSession(ctx, a.ID)
		return err == nil && s.HostSeenAt != nil
	})
	time.Sleep(50 * time.Millisecond) // from the store write to the queue
	state := model.AgentStopped
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state}); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() { sent <- e.m.Send(ctx, a.ID, "hi", nil) }()
	if cmds := <-old; len(cmds) != 0 {
		t.Fatalf("the old host's poll took %d commands", len(cmds))
	}
	cmds, err := e.m.PollCommands(ctx, a.ID, 10*time.Second)
	if err != nil || len(cmds) != 1 {
		t.Fatalf("the new host's poll = %+v, %v; want the message", cmds, err)
	}
	if err := e.m.AckCommand(ctx, a.ID, cmds[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Errorf("Send = %v", err)
	}
}

func TestSendWhileHostStartsAndAfterFirstPoll(t *testing.T) {
	q := agent.NewQueueWithAckTimeout(100 * time.Millisecond)
	spawned := make(chan struct{})
	e := newStartEnv(t, 2*time.Second, func(c *agent.ManagerConfig) { c.Queue = q },
		func(func() string) agent.Spawner {
			return func(string) (agent.HostProcess, error) {
				close(spawned)
				return agent.HostProcess{PID: 123, Done: make(chan struct{})}, nil
			}
		})
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: e.repo, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	state, old := model.AgentStopped, time.Now().Add(-10*time.Minute)
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &old}); err != nil {
		t.Fatal(err)
	}
	errch := make(chan error, 2)
	go func() { errch <- e.m.Send(ctx, a.ID, "first", nil) }()
	<-spawned
	// Wait until resume has published its updated session and process.
	deadline := time.Now().Add(2 * time.Second)
	for {
		s, err := e.st.GetAgentSession(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s.HostPID == 123 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("resume did not publish the host")
		}
		time.Sleep(time.Millisecond)
	}
	go func() { errch <- e.m.Send(ctx, a.ID, "second", nil) }()
	time.Sleep(400 * time.Millisecond)
	commands, err := e.m.PollCommands(ctx, a.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 2 {
		t.Fatalf("poll returned %d commands, want 2", len(commands))
	}
	for _, c := range commands {
		if !q.Ack(a.ID, c.ID) {
			t.Fatal("ack failed")
		}
	}
	for range 2 {
		if err := <-errch; err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
	// The host polled a moment ago, so it still counts as there and a command
	// it does not ack is held past the 100ms ack timeout, up to the queue's
	// 5 minute cap. Bound the wait with the context: waiting for the cap to
	// return ErrNotReachable made this one test take 300s.
	waitCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := e.m.Send(waitCtx, a.ID, "after poll", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send after poll = %v, want DeadlineExceeded", err)
	}
}

func TestShellResumesStoppedSessionAndRecordsTheResult(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	if err := e.m.Shell(t.Context(), a.ID, "echo shell-ran-here"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "host/shell event", func() bool { return e.hasEvent(t, a.ID, "shell-ran-here") })
}

func TestShellRejectsBlankAndLongCommands(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	for _, cmd := range []string{"  ", strings.Repeat("x", agent.MaxShellCommand+1)} {
		if err := e.m.Shell(t.Context(), a.ID, cmd); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Shell(%d bytes) = %v, want ErrInvalid", len(cmd), err)
		}
	}
}

func TestStartInEmptyRepositoryMakesInitialCommit(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	// Make the repository empty again, as after git init.
	if err := os.RemoveAll(filepath.Join(e.repo, ".git")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", e.repo, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if a.State == model.AgentFailed {
		t.Fatalf("state = %s (%s)", a.State, a.StateDetail)
	}
	out, err := exec.Command("git", "-C", e.repo, "show", "HEAD:README.md").Output()
	if err != nil || !strings.HasPrefix(string(out), "# Module") {
		t.Errorf("README.md = %q, %v", out, err)
	}
	evs, err := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var warned bool
	for _, ev := range evs {
		if ev.Type == "host/warning" && strings.Contains(string(ev.Payload), "initial commit") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("no initial commit warning in %d events", len(evs))
	}
}

func TestOmitOldEvents(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("omit"), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 2000)
	if _, err := e.st.AppendAgentEvents(ctx, a.ID, []model.AgentEvent{{Seq: 1, Source: "claude", Type: "assistant",
		Payload: []byte(`{"message":{"content":[{"type":"text","text":"` + long + `"}]}}`)}}); err != nil {
		t.Fatal(err)
	}
	state, finished := model.AgentFinished, time.Now().Add(-40*24*time.Hour)
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, FinishedAt: &finished}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetAgentEventsRetentionDays(ctx, "tester", 30); err != nil {
		t.Fatal(err)
	}
	if err := e.m.OmitOldEvents(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	evs, err := e.st.AgentEvents(ctx, a.ID, 0, 10)
	if err != nil || len(evs) != 1 || !strings.Contains(string(evs[0].Payload), store.OmittedNote) {
		t.Errorf("events = %+v, %v", evs, err)
	}
}
