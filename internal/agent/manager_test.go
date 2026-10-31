package agent_test

import (
	"context"
	"errors"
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

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/agent/host"
	"github.com/ksoichiro/fuda/internal/agent/stubclaude"
	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
)

// stubEnv switches the test binary into stub claude, so the hosts started by
// these tests run a real child process without building fuda first.
const stubEnv = "FUDA_MANAGER_TEST_STUB_CLAUDE"

func TestMain(m *testing.M) {
	if os.Getenv(stubEnv) == "1" {
		os.Exit(stubclaude.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

const testToken = "secret"

type startEnv struct {
	st   *store.Store
	m    *agent.Manager
	repo string
	root string
}

// newStartEnv builds a manager over a real git repository and a project MOD
// with task MOD-1. The spawner runs host.Run in a goroutine against a server
// built from server.New, with the stub claude.
func newStartEnv(t *testing.T, startWait time.Duration, tune func(*agent.ManagerConfig), spawn func(serverURL func() string) agent.Spawner) *startEnv {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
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
	cfg := agent.ManagerConfig{Worktrees: agent.Worktrees{Root: e.root}, StartWait: startWait}
	if tune != nil {
		tune(&cfg)
	}
	if spawn != nil {
		cfg.Spawn = spawn(func() string { return ts.URL })
	}
	e.m = agent.NewManager(st, cfg)
	handler = server.New(st, server.Options{Version: "test", Token: testToken, Agent: e.m})

	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &e.repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	return e
}

// hostSpawner runs host.Run in a goroutine, as the real spawner runs the host
// process. The hosts are stopped and waited for when the test ends.
func hostSpawner(t *testing.T) func(serverURL func() string) agent.Spawner {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return func(serverURL func() string) agent.Spawner {
		var wg sync.WaitGroup
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(func() { cancel(); wg.Wait() })
		return func(sessionID string) (agent.HostProcess, error) {
			c := client.New(serverURL(), "fuda-agent-host", testToken)
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = host.Run(ctx, host.Config{
					SessionID:   sessionID,
					Client:      c,
					ClaudeArgv:  []string{exe, "--init-after-first-message"},
					Env:         append(os.Environ(), stubEnv+"=1"),
					IdleTimeout: time.Minute,
				})
			}()
			return agent.HostProcess{}, nil
		}
	}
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
	if a.Model != "opus" || a.Branch != filepath.Base(a.WorktreePath) {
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
	} {
		if _, err := startTask(t, e, in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: Start = %v, want ErrInvalid", name, err)
		}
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
