package agent_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// manualWorktree adds a worktree to the project's repository by hand, as the
// owner or Claude Code would, and returns its path.
func manualWorktree(t *testing.T, e *startEnv, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command("git", "-C", e.repo, "worktree", "add", "-q", "-b", name, dir).CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	return dir
}

func findRow(t *testing.T, r *model.DiskReport, path string) model.DiskWorktree {
	t.Helper()
	want, _ := filepath.EvalSymlinks(path)
	for _, w := range r.Worktrees {
		if w.Path == want {
			return w
		}
	}
	t.Fatalf("no row for %s in %+v", path, r.Worktrees)
	return model.DiskWorktree{}
}

func TestStopHostKeepsWorktreeAndContinueResumes(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startIdle(t, e)

	if err := e.m.StopHost(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t, a.ID); got != model.AgentStopped {
		t.Errorf("state = %s, want stopped", got)
	}
	if _, err := os.Stat(a.WorktreePath); err != nil {
		t.Errorf("worktree is gone: %v", err)
	}
	if err := e.m.Send(t.Context(), a.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle after Continue", func() bool { return e.state(t, a.ID) == model.AgentIdle })
}

func TestStopHostNeedsIdle(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	if err := e.m.StopHost(t.Context(), a.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("StopHost of a running session = %v, want ErrConflict", err)
	}
}

func TestWorktreeDiskListsSessionManualAndUnregistered(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startStopped(t, e)
	ignoredCache(t, a.WorktreePath)
	manual := manualWorktree(t, e, "manual")
	leftover := filepath.Join(e.root, "mod", "gone-1")
	if err := os.MkdirAll(filepath.Join(leftover, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	r, err := e.m.WorktreeDisk(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := findRow(t, r, a.WorktreePath)
	if s.Session == nil || s.Session.TaskDisplayID != "MOD-1" || s.Session.State != model.AgentStopped {
		t.Errorf("session row = %+v", s.Session)
	}
	if s.IgnoredBytes < 2048 || s.SizeBytes < s.IgnoredBytes || !s.CanClean || s.ProjectPrefix != "MOD" {
		t.Errorf("session worktree = %+v", s)
	}
	// ignoredCache leaves an untracked .gitignore, which counts as a change.
	if !s.Dirty || s.CanRemove {
		t.Errorf("untracked .gitignore should make the row dirty and not removable: %+v", s)
	}
	m := findRow(t, r, manual)
	if m.Session != nil || m.Branch != "manual" || !m.Registered || m.Dirty {
		t.Errorf("manual worktree = %+v", m)
	}
	l := findRow(t, r, leftover)
	if l.Registered || !l.CanRemove || l.CanClean {
		t.Errorf("leftover = %+v", l)
	}
	for i := 1; i < len(r.Worktrees); i++ {
		if r.Worktrees[i-1].SizeBytes < r.Worktrees[i].SizeBytes {
			t.Errorf("not sorted by size at %d", i)
		}
	}
	if r.FreeBytes == 0 || r.TotalBytes < r.FreeBytes {
		t.Errorf("free/total = %d/%d", r.FreeBytes, r.TotalBytes)
	}
}

func TestWorktreeDiskMarksWorkingAndDirty(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	manual := manualWorktree(t, e, "dirty")
	if err := os.WriteFile(filepath.Join(manual, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := e.m.WorktreeDisk(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s := findRow(t, r, a.WorktreePath); s.CanClean || s.CanRemove || s.BlockedReason == "" {
		t.Errorf("running row = %+v", s)
	}
	if d := findRow(t, r, manual); !d.Dirty || !d.CanClean || d.CanRemove || d.BlockedReason == "" {
		t.Errorf("dirty row = %+v", d)
	}
}

func TestCleanWorktreeNowStopsIdleSessionThenCleans(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startIdle(t, e)
	cache := ignoredCache(t, a.WorktreePath)

	freed, err := e.m.CleanWorktreeNow(t.Context(), "", a.WorktreePath)
	if err != nil {
		t.Fatal(err)
	}
	if freed < 2048 {
		t.Errorf("freed = %d", freed)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("cache is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.WorktreePath, "a.txt")); err != nil {
		t.Errorf("tracked file removed: %v", err)
	}
	if got := e.state(t, a.ID); got != model.AgentStopped {
		t.Errorf("state = %s, want stopped", got)
	}
	if !hasHostEvent(t, e, a.ID, "host/worktree_cleaned") {
		t.Error("no host/worktree_cleaned event")
	}
	// Continue works on the cleaned tree.
	if err := e.m.Send(t.Context(), a.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle after Continue", func() bool { return e.state(t, a.ID) == model.AgentIdle })
}

func TestCleanWorktreeNowRefusesWorkingSession(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	cache := ignoredCache(t, a.WorktreePath)

	if _, err := e.m.CleanWorktreeNow(t.Context(), "", a.WorktreePath); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("CleanWorktreeNow of a running session = %v, want ErrConflict", err)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Errorf("cache of a running session was removed: %v", err)
	}
	if got := e.state(t, a.ID); got != model.AgentRunning {
		t.Errorf("state = %s, want running", got)
	}
}

func TestCleanWorktreeNowWithoutSession(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, nil)
	manual := manualWorktree(t, e, "manual")
	cache := ignoredCache(t, manual)

	freed, err := e.m.CleanWorktreeNow(t.Context(), "", manual)
	if err != nil || freed < 2048 {
		t.Fatalf("CleanWorktreeNow = %d, %v", freed, err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("cache is still there: %v", err)
	}
}

func TestDiskOperationsIgnorePathsOutsideTheListing(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, nil)
	other := t.TempDir()
	keep := filepath.Join(other, "keep.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CleanWorktreeNow(t.Context(), "", other); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("clean of an unlisted path = %v, want ErrNotFound", err)
	}
	if err := e.m.RemoveWorktreeNow(t.Context(), "", other); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("remove of an unlisted path = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("file outside the listing was touched: %v", err)
	}
}

func TestRemoveWorktreeNow(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))

	t.Run("clean manual worktree goes, branch stays", func(t *testing.T) {
		manual := manualWorktree(t, e, "clean")
		if err := e.m.RemoveWorktreeNow(t.Context(), "", manual); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(manual); !os.IsNotExist(err) {
			t.Errorf("worktree remains: %v", err)
		}
		out, _ := exec.Command("git", "-C", e.repo, "branch", "--list", "clean").Output()
		if len(out) == 0 {
			t.Error("branch was deleted")
		}
	})
	t.Run("dirty manual worktree is refused", func(t *testing.T) {
		manual := manualWorktree(t, e, "dirty")
		if err := os.WriteFile(filepath.Join(manual, "new.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := e.m.RemoveWorktreeNow(t.Context(), "", manual); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("remove of a dirty worktree = %v, want ErrConflict", err)
		}
		if _, err := os.Stat(filepath.Join(manual, "new.txt")); err != nil {
			t.Errorf("dirty worktree was touched: %v", err)
		}
	})
	t.Run("empty unregistered directory goes, one with files stays", func(t *testing.T) {
		empty := filepath.Join(e.root, "mod", "gone-empty")
		full := filepath.Join(e.root, "mod", "gone-full")
		for _, d := range []string{filepath.Join(empty, "sub"), full} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(full, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := e.m.RemoveWorktreeNow(t.Context(), "", empty); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(empty); !os.IsNotExist(err) {
			t.Errorf("empty directory remains: %v", err)
		}
		if err := e.m.RemoveWorktreeNow(t.Context(), "", full); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("remove of a directory with files = %v, want ErrConflict", err)
		}
		if _, err := os.Stat(filepath.Join(full, "f")); err != nil {
			t.Errorf("file was removed: %v", err)
		}
	})
	t.Run("a session's worktree is refused", func(t *testing.T) {
		a := startStopped(t, e)
		if err := e.m.RemoveWorktreeNow(t.Context(), "", a.WorktreePath); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("remove of a session worktree = %v, want ErrConflict", err)
		}
		if _, err := os.Stat(a.WorktreePath); err != nil {
			t.Errorf("worktree was removed: %v", err)
		}
	})
}

func TestRemoveWorktreeNowOfFinishedSession(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startStopped(t, e)
	// The finish kept the worktree (it was dirty at that time).
	if _, err := e.st.RecordAgentFinish(t.Context(), "tester", model.DisplayID{Prefix: "MOD", Number: 1}, "done", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.m.RemoveWorktreeNow(t.Context(), "", a.WorktreePath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("worktree remains: %v", err)
	}
}

func TestWorktreeDiskReportsTheTaskStatusAndTheBranchState(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startStopped(t, e)
	merged := manualWorktree(t, e, "merged")
	gitIn(t, merged, "commit", "-q", "--allow-empty", "-m", "merged work")
	gitIn(t, e.repo, "merge", "-q", "--no-ff", "--no-edit", "merged")
	open := manualWorktree(t, e, "open")
	gitIn(t, open, "commit", "-q", "--allow-empty", "-m", "open work")
	// A squash merge leaves no trace in git, only on the pull request.
	squashed := manualWorktree(t, e, "squashed")
	gitIn(t, squashed, "commit", "-q", "--allow-empty", "-m", "squashed work")
	detached := manualWorktree(t, e, "detached")
	gitIn(t, detached, "checkout", "-q", "--detach")
	id := model.DisplayID{Prefix: "MOD", Number: 1}
	if _, err := e.st.LinkPullRequest(t.Context(), "tester", id,
		model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/1", Branch: "squashed"}); err != nil {
		t.Fatal(err)
	}
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.RecordPullRequestCheck(t.Context(), d.PullRequests[0].ID,
		model.PRCheck{State: "MERGED", HeadSHA: strings.TrimSpace(gitIn(t, squashed, "rev-parse", "HEAD"))}, time.Now()); err != nil {
		t.Fatal(err)
	}

	r, err := e.m.WorktreeDisk(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := findRow(t, r, a.WorktreePath)
	if s.Session == nil || s.Session.TaskTitle != "x" || s.Session.TaskStatusCategory != d.StatusCategory {
		t.Errorf("session = %+v, want category %s", s.Session, d.StatusCategory)
	}
	for path, want := range map[string]string{
		a.WorktreePath: model.BranchContained, merged: model.BranchMerged, open: model.BranchNotMerged,
		squashed: model.BranchPRMerged, detached: "",
	} {
		if got := findRow(t, r, path).BranchState; got != want {
			t.Errorf("%s: branch state = %q, want %q", filepath.Base(path), got, want)
		}
	}

	// Commits after the merged pull request are not in it.
	gitIn(t, squashed, "commit", "-q", "--allow-empty", "-m", "more")
	if r, err = e.m.WorktreeDisk(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := findRow(t, r, squashed).BranchState; got != model.BranchNotMerged {
		t.Errorf("after another commit: branch state = %q, want not_merged", got)
	}
}

func TestWorktreeDiskShowsTheTaskOfAnUnregisteredDirectory(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startStopped(t, e)
	gitIn(t, e.repo, "worktree", "remove", "--force", a.WorktreePath)
	if err := os.MkdirAll(filepath.Join(a.WorktreePath, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	r, err := e.m.WorktreeDisk(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The remove endpoint refuses it while the session is not finished, so the
	// row must not offer it.
	l := findRow(t, r, a.WorktreePath)
	if l.Registered || l.Session == nil || l.Session.TaskDisplayID != "MOD-1" || l.CanRemove || l.BlockedReason == "" {
		t.Errorf("leftover of an unfinished session = %+v", l)
	}

	if _, err := e.st.RecordAgentFinish(t.Context(), "tester", model.DisplayID{Prefix: "MOD", Number: 1}, "done", ""); err != nil {
		t.Fatal(err)
	}
	if r, err = e.m.WorktreeDisk(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l = findRow(t, r, a.WorktreePath); l.Session == nil || !l.CanRemove {
		t.Errorf("leftover of a finished session = %+v", l)
	}
	if err := e.m.RemoveWorktreeNow(t.Context(), "", a.WorktreePath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("directory remains: %v", err)
	}
}
