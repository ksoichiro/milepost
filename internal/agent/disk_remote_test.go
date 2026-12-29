package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func (r *remoteRig) disk(m *Manager) *model.DiskReport {
	r.Helper()
	d, err := m.WorktreeDisk(r.Context())
	r.must(err)
	return d
}

func TestDiskOfARunner(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	left := filepath.Join(r.exec.Worktrees.Root, "run", "left")
	r.must(os.MkdirAll(left, 0o700))

	d := r.disk(m)
	if len(d.Runners) != 2 || d.Runners[0].ID != model.LocalRunnerID || d.Runners[1].Name != "studio" || d.Runners[1].Error != "" || d.Runners[1].TotalBytes == 0 {
		t.Fatalf("runners = %+v", d.Runners)
	}
	rows := map[string]model.DiskWorktree{}
	for _, w := range d.Worktrees {
		if w.RunnerID != r.runnerID {
			t.Errorf("row = %+v", w)
		}
		rows[w.Path] = w
	}
	mine := rows[a.WorktreePath]
	if len(rows) != 2 || !mine.Registered || mine.ProjectPrefix != "RUN" || mine.Session == nil || mine.Session.SessionID != a.ID || mine.BranchState == model.BranchUnknown {
		t.Fatalf("rows = %+v", d.Worktrees)
	}

	r.must(m.RemoveWorktreeNow(t.Context(), r.runnerID, left))
	if isDir(left) {
		t.Error("the empty directory is still there")
	}
	// The path is one of the runner, not of the server.
	if err := m.RemoveWorktreeNow(t.Context(), "", a.WorktreePath); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("remove without the runner = %v", err)
	}
	if err := m.RemoveWorktreeNow(t.Context(), r.runnerID, a.WorktreePath); !errors.Is(err, store.ErrConflict) {
		t.Errorf("remove of a session's worktree = %v", err)
	}

	r.away(stop)
	d = r.disk(m)
	if len(d.Worktrees) != 0 || !strings.HasPrefix(d.Runners[1].Error, "Runner studio is offline") || d.Runners[0].Error != "" {
		t.Fatalf("while away: %+v", d)
	}
	if _, err := m.CleanWorktreeNow(t.Context(), r.runnerID, a.WorktreePath); !errors.Is(err, store.ErrUnavailable) {
		t.Errorf("clean while away = %v", err)
	}
}

func TestCleanAWorktreeOnARunner(t *testing.T) {
	t.Parallel()
	r, m, _, a, _ := runningSession(t, false)
	r.must(os.WriteFile(filepath.Join(r.repo, ".git", "info", "exclude"), []byte("cache/\n"), 0o600))
	cache := filepath.Join(a.WorktreePath, "cache")
	r.must(os.MkdirAll(cache, 0o700))
	r.must(os.WriteFile(filepath.Join(cache, "x"), make([]byte, 1<<16), 0o600))
	if _, err := m.CleanWorktreeNow(t.Context(), r.runnerID, a.WorktreePath); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("clean while the agent works = %v", err)
	}
	idle := model.AgentIdle
	r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &idle}))
	end := r.hostOf(m, a.ID, func(c Command) {
		if c.Kind == "stop" {
			stopped := model.AgentStopped
			r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped}))
			r.silent(a.ID)
		}
	})
	defer end()
	freed, err := m.CleanWorktreeNow(t.Context(), r.runnerID, a.WorktreePath)
	r.must(err)
	if freed < 1<<16 || isDir(cache) || !isDir(a.WorktreePath) {
		t.Fatalf("freed %d, cache there %v", freed, isDir(cache))
	}
}

// idleWithHost is a session that waits for the owner. The server heard from its
// host just now, so nothing but the runner can tell that the host is gone.
func (r *remoteRig) idleWithHost(id string) {
	r.Helper()
	idle, now := model.AgentIdle, time.Now()
	r.must(r.st.UpdateAgentSession(r.Context(), id, model.AgentSessionUpdate{State: &idle, HostSeenAt: &now}))
}

func (h *fakeHosts) killAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.alive)
}

// TestCleanWhenTheHostSaysNothing: a host that was killed, or that hangs,
// stores no host/exit event. The runner knows that it is gone.
func TestCleanWhenTheHostSaysNothing(t *testing.T) {
	t.Parallel()
	for name, killed := range map[string]bool{"killed": true, "hangs": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, m, h, a, _ := runningSession(t, false)
			r.idleWithHost(a.ID)
			if killed {
				h.killAll()
			}
			_, err := m.CleanWorktreeNow(t.Context(), r.runnerID, a.WorktreePath)
			r.must(err)
			if got := r.task().AgentSessions[0].State; got != model.AgentStopped || h.running() != 0 {
				t.Fatalf("session is %s, %d hosts", got, h.running())
			}
			if asked := r.count(model.RunnerJobSessionStop) > 0; asked == killed {
				t.Fatalf("the runner was asked to stop the host: %v", asked)
			}
		})
	}
}

// TestRestartAfterTheHostWasKilled: the stop meant for the old host must not
// reach the new one, which starts before that command would have expired.
func TestRestartAfterTheHostWasKilled(t *testing.T) {
	t.Parallel()
	r, m, h, a, _ := runningSession(t, false)
	m.queue.ackTimeout = time.Minute
	r.idleWithHost(a.ID)
	h.killAll()
	r.must(m.Restart(t.Context(), a.ID))
	if h.running() != 1 {
		t.Fatalf("%d hosts", h.running())
	}
	if cmds := m.queue.Poll(t.Context(), a.ID, 10*time.Millisecond); len(cmds) != 0 {
		t.Fatalf("the new host was told %+v", cmds)
	}
}
