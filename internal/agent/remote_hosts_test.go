package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/store"
)

const (
	sessionA = "01J00000000000000000000000"
	sessionB = "01J00000000000000000000001"
)

// machine is a process table: process ID to start time.
type machine struct {
	mu      sync.Mutex
	procs   map[int]string
	next    int
	signals []string
	// deaf processes ignore SIGTERM.
	deaf  bool
	blind bool
}

func (m *machine) hosts(t *testing.T) *HostSet {
	return &HostSet{
		Dir: filepath.Join(t.TempDir(), "hosts"), Grace: 150 * time.Millisecond,
		Spawn: func(SessionLaunch) (HostProcess, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.next++
			m.procs[m.next] = "start " + strconv.Itoa(m.next)
			return HostProcess{PID: m.next}, nil
		},
		StartTime: func(pid int) (string, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.blind {
				return "", errors.New("no ps")
			}
			return m.procs[pid], nil
		},
		Signal: func(pid int, sig syscall.Signal) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.signals = append(m.signals, strconv.Itoa(pid)+" "+sig.String())
			if sig == syscall.SIGKILL || !m.deaf {
				delete(m.procs, pid)
			}
			return nil
		},
	}
}

func newMachine() *machine { return &machine{procs: map[int]string{}, next: 100} }

func wantLive(t *testing.T, h *HostSet, want ...string) {
	t.Helper()
	if got, err := h.Live(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("live = %v, want %v", got, want)
	}
}

func TestHostSetLife(t *testing.T) {
	t.Parallel()
	m := newMachine()
	h := m.hosts(t)
	wantLive(t, h)
	for _, id := range []string{sessionA, sessionB, sessionA} {
		if err := h.Launch(t.Context(), SessionLaunch{SessionID: id, Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	wantLive(t, h, sessionA, sessionB)
	if want := []string{"101 terminated"}; !slices.Equal(m.signals, want) {
		t.Fatalf("signals = %v, want %v: a second launch replaces the first host", m.signals, want)
	}
	// Another process of the runner, started later, knows them too.
	again := m.hosts(t)
	again.Dir = h.Dir
	wantLive(t, again, sessionA, sessionB)
	for range 2 {
		if err := again.Stop(t.Context(), sessionA); err != nil {
			t.Fatal(err)
		}
	}
	wantLive(t, again, sessionB)
	if len(m.signals) != 2 {
		t.Fatalf("signals = %v", m.signals)
	}
}

func TestHostSetKillsADeafHost(t *testing.T) {
	t.Parallel()
	m := newMachine()
	m.deaf = true
	h := m.hosts(t)
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionA}); err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(t.Context(), sessionA); err != nil {
		t.Fatal(err)
	}
	if want := []string{"101 terminated", "101 killed"}; !slices.Equal(m.signals, want) {
		t.Fatalf("signals = %v, want %v", m.signals, want)
	}
}

// TestHostSetSparesAnotherProcess: the process ID of a host that is gone can
// belong to any other program after a while.
func TestHostSetSparesAnotherProcess(t *testing.T) {
	t.Parallel()
	m := newMachine()
	h := m.hosts(t)
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionA}); err != nil {
		t.Fatal(err)
	}
	m.procs[101] = "start of something else"
	if err := h.Stop(t.Context(), sessionA); err != nil {
		t.Fatal(err)
	}
	wantLive(t, h)
	if len(m.signals) != 0 {
		t.Fatalf("signals = %v", m.signals)
	}
}

func TestHostSetWhenItCannotLook(t *testing.T) {
	t.Parallel()
	m := newMachine()
	h := m.hosts(t)
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionA}); err != nil {
		t.Fatal(err)
	}
	m.blind = true
	wantLive(t, h, sessionA)
	if err := h.Stop(t.Context(), sessionA); err == nil {
		t.Fatal("a host that could not be looked for was stopped")
	}
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionA}); err == nil {
		t.Fatal("a second host was started")
	}
	if len(m.signals) != 0 || m.next != 101 {
		t.Fatalf("signals = %v, %d processes", m.signals, m.next-100)
	}
}

func TestHostSetRefuses(t *testing.T) {
	t.Parallel()
	h := newMachine().hosts(t)
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: "../../x"}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("bad ID: %v", err)
	}
	if err := h.Stop(t.Context(), "../../x"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("bad ID: %v", err)
	}
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionA, Dir: "/none"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing directory: %v", err)
	}
	// It is gone before it could be written down.
	h.StartTime = func(int) (string, error) { return "", nil }
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionA}); err == nil {
		t.Fatal("a host that exited at once counts as started")
	}
	wantLive(t, h)
}

func TestRemoteHosts(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	m := newMachine()
	r.exec.Hosts = m.hosts(t)
	task, err := r.st.CreateTask(t.Context(), "test", "RUN", newTaskInput("work"))
	r.must(err)
	sid := newSession(t, r.st, task.DisplayID)
	var token string
	launch := r.exec.Hosts.Spawn
	r.exec.Hosts.Spawn = func(in SessionLaunch) (HostProcess, error) {
		token = in.Token
		return launch(in)
	}
	r.during = once("session.launch", diesAfter)
	r.start()
	r.q.pin(r.runnerID)
	hosts := RemoteHosts{r.q}
	r.must(hosts.Launch(withWork(t.Context(), "start-1"), sid, r.repo, "claude"))
	if m.next != 101 {
		t.Fatalf("%d hosts were started", m.next-100)
	}
	if got, err := r.st.RunnerSessionByToken(t.Context(), token); err != nil || got.SessionID != sid || got.RunnerID != r.runnerID {
		t.Fatalf("the host got the token of %+v, %v", got, err)
	}
	live, err := hosts.Live(t.Context())
	r.must(err)
	if !slices.Equal(live, []string{sid}) {
		t.Fatalf("live = %v", live)
	}
	r.must(hosts.Stop(t.Context(), sid))
	if live, err = hosts.Live(t.Context()); err != nil || len(live) != 0 {
		t.Fatalf("live = %v, %v", live, err)
	}
	if err := hosts.Launch(t.Context(), sid, "/none", "claude"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing directory: %v", err)
	}
}

func TestRemoveOwned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := newRepo(t)
	root := t.TempDir()
	mine, other := Worktrees{Root: root, Owner: "job-1"}, Worktrees{Root: root, Owner: "job-2"}
	made := map[string]Worktree{}
	for name, w := range map[string]Worktrees{"mine": mine, "gone": mine, "other": other, "plain": {Root: root}} {
		wt, err := w.Create(ctx, repo, "RUN-1")
		if err != nil {
			t.Fatal(err)
		}
		made[name] = wt
	}
	if err := os.RemoveAll(made["gone"].Path); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := mine.RemoveOwned(ctx, repo); err != nil {
			t.Fatal(err)
		}
	}
	for name, kept := range map[string]bool{"mine": false, "gone": false, "other": true, "plain": true} {
		if exists(made[name].Path) != kept || mine.branchExists(ctx, repo, made[name].Branch) != kept {
			t.Errorf("%s: directory %t, branch %t, want both %t", name, exists(made[name].Path), mine.branchExists(ctx, repo, made[name].Branch), kept)
		}
	}
}

// TestBaseFromOrigin: the branch a stacked task starts from can have been made
// on another machine.
func TestBaseFromOrigin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	origin := newRepo(t)
	repo := filepath.Join(t.TempDir(), "clone")
	gitIn(t, origin, "clone", "-q", origin, repo)
	gitIn(t, origin, "checkout", "-q", "-b", "feat")
	gitIn(t, origin, "commit", "-q", "--allow-empty", "-m", "on feat")
	tip := gitIn(t, origin, "rev-parse", "HEAD")
	w := Worktrees{Root: t.TempDir()}
	if _, err := w.CreateFrom(ctx, repo, "RUN-1", Base{Branch: "feat"}); !errors.Is(err, ErrBaseMissing) {
		t.Fatalf("without OriginBase: %v", err)
	}
	w.OriginBase = true
	wt, err := w.CreateFrom(ctx, repo, "RUN-1", Base{Branch: "feat"})
	if err != nil || wt.BaseCommit != tip {
		t.Fatalf("worktree = %+v, %v, want base %s", wt, err, tip)
	}
	if _, err := w.CreateFrom(ctx, repo, "RUN-1", Base{Branch: "none"}); !errors.Is(err, ErrBaseMissing) {
		t.Fatalf("a branch nobody has: %v", err)
	}
	// The local branch wins: it can have commits that are not pushed yet.
	gitIn(t, repo, "branch", "feat", "main")
	if wt, err = w.CreateFrom(ctx, repo, "RUN-1", Base{Branch: "feat"}); err != nil || wt.BaseCommit == tip {
		t.Fatalf("worktree = %+v, %v", wt, err)
	}
}

func TestHostSetRemovesOldFiles(t *testing.T) {
	t.Parallel()
	const sessionC, sessionD = "01J00000000000000000000002", "01J00000000000000000000003"
	h := newMachine().hosts(t)
	h.Files = filepath.Join(t.TempDir(), "agents")
	if err := h.RemoveOldFiles(time.Now()); err != nil {
		t.Fatalf("without a directory: %v", err)
	}
	for _, dir := range []string{"plugin", "ask-chat"} {
		if err := os.MkdirAll(filepath.Join(h.Files, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-48 * time.Hour)
	put := func(at time.Time, names ...string) {
		for _, n := range names {
			p := filepath.Join(h.Files, n)
			var err error
			if filepath.Dir(n) != "." {
				err = os.Mkdir(p, 0o700)
			} else {
				err = os.WriteFile(p, []byte("x"), 0o600)
			}
			if err = errors.Join(err, os.Chtimes(p, at, at)); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A is old, B has a host, C wrote its log lately, D left only its plugin.
	put(old, sessionA+".jsonl", sessionA+".taken", sessionA+".log", "plugin/"+sessionA, "ask-chat/"+sessionA)
	put(old, sessionB+".jsonl", "plugin/"+sessionB, "ask-chat/"+sessionB)
	put(old, sessionC+".jsonl", "plugin/"+sessionC)
	put(time.Now(), sessionC+".log")
	put(old, "plugin/"+sessionD)
	put(old, "notes.log", sessionA+".txt", "plugin/other")
	if err := h.Launch(t.Context(), SessionLaunch{SessionID: sessionB}); err != nil {
		t.Fatal(err)
	}
	left := func() []string {
		var out []string
		for _, g := range []string{"*.*", "plugin/*", "ask-chat/*"} {
			m, _ := filepath.Glob(filepath.Join(h.Files, g))
			for _, p := range m {
				rel, _ := filepath.Rel(h.Files, p)
				out = append(out, rel)
			}
		}
		slices.Sort(out)
		return out
	}
	want := []string{sessionA + ".txt", sessionB + ".jsonl", sessionC + ".jsonl", sessionC + ".log", "ask-chat/" + sessionB, "notes.log",
		"plugin/" + sessionB, "plugin/" + sessionC, "plugin/other"}
	(&RemoteExecutor{Hosts: h}).KeepFiles(24 * time.Hour)
	for deadline := time.Now().Add(5 * time.Second); !slices.Equal(left(), want); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("left %q, want %q", left(), want)
		}
	}
	// Not again within the hour.
	put(old, sessionA+".jsonl")
	h.keepFiles(24 * time.Hour)
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(h.Files, sessionA+".jsonl")); err != nil {
		t.Fatal(err)
	}
}
