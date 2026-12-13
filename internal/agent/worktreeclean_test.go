package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
)

// ignoredCache puts an ignored directory with a file into the worktree and
// returns the file's path. The .gitignore stays, being untracked and not
// ignored.
func ignoredCache(t *testing.T, wt string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(wt, ".gitignore"), []byte("cache/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wt, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(wt, "cache", "blob")
	if err := os.WriteFile(f, []byte(strings.Repeat("x", 2048)), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func hasHostEvent(t *testing.T, e *startEnv, sid, typ string) bool {
	t.Helper()
	evs, err := e.st.AgentEvents(t.Context(), sid, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type == typ {
			return true
		}
	}
	return false
}

func TestCleanStoppedWorktreesRemovesIgnoredFilesOnly(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.WorktreeCleanAfter = time.Nanosecond }, hostSpawner(t))
	a := startStopped(t, e)
	cache := ignoredCache(t, a.WorktreePath)
	keep := filepath.Join(a.WorktreePath, "notes.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := e.m.CleanStoppedWorktrees(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("ignored file is still there: %v", err)
	}
	for _, p := range []string{keep, filepath.Join(a.WorktreePath, ".gitignore"), filepath.Join(a.WorktreePath, "a.txt")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	if !hasHostEvent(t, e, a.ID, "host/worktree_cleaned") {
		t.Error("no host/worktree_cleaned event")
	}
	if got := e.state(t, a.ID); got != model.AgentStopped {
		t.Errorf("state = %s, want stopped", got)
	}
}

func TestCleanStoppedWorktreesWaitsAfterStop(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startStopped(t, e)
	cache := ignoredCache(t, a.WorktreePath)

	if err := e.m.CleanStoppedWorktrees(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Errorf("cleaned before the wait is over: %v", err)
	}
}

func TestCleanStoppedWorktreesLeavesLiveSessions(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.WorktreeCleanAfter = time.Nanosecond }, hostSpawner(t))
	a, err := startTask(t, e, agent.StartInput{Prompt: "work"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	cache := ignoredCache(t, a.WorktreePath)

	if err := e.m.CleanStoppedWorktrees(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Errorf("idle session's worktree was cleaned: %v", err)
	}
}
