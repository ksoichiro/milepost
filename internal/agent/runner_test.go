package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
)

var errOffline = errors.New("runner is offline")

// offlineWorktrees is a runner that cannot tell what is at a path.
type offlineWorktrees struct {
	agent.Worktrees
	recreated *bool
}

func (offlineWorktrees) Check(context.Context, string) (agent.WorktreeState, error) {
	return agent.WorktreeState{}, errOffline
}

func (w offlineWorktrees) Recreate(ctx context.Context, repo, path, branch string) (agent.Worktree, []string, error) {
	*w.recreated = true
	return w.Worktrees.Recreate(ctx, repo, path, branch)
}

func (w offlineWorktrees) Restore(ctx context.Context, repo, path, branch, base string) (agent.Worktree, []string, error) {
	*w.recreated = true
	return w.Worktrees.Restore(ctx, repo, path, branch, base)
}

// A runner that does not answer must not look like a worktree that is gone:
// Continue would make a second one, and Changes would show none.
func TestUnknownWorktreeStateIsNotGone(t *testing.T) {
	recreated := false
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) {
		c.Worktrees = offlineWorktrees{Worktrees: c.Worktrees.(agent.Worktrees), recreated: &recreated}
	}, hostSpawner(t))
	a := startStopped(t, e)

	if _, err := e.m.Changes(t.Context(), a.ID); !errors.Is(err, errOffline) {
		t.Errorf("Changes = %v, want the runner's error", err)
	}
	if _, err := e.m.ReadFile(t.Context(), a.ID, "a.txt"); !errors.Is(err, errOffline) {
		t.Errorf("ReadFile = %v, want the runner's error", err)
	}
	if err := e.m.Send(t.Context(), a.ID, "again", nil); !errors.Is(err, errOffline) {
		t.Errorf("Send = %v, want the runner's error", err)
	}
	if recreated {
		t.Error("the worktree was made again")
	}
}

type noRepos struct{ runner.Local }

func (noRepos) CheckDir(context.Context, string) error { return errors.New("not here") }

func TestStartAsksTheRepoReader(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.RepoReader = noRepos{} }, hostSpawner(t))
	if _, err := startTask(t, e, agent.StartInput{Prompt: "hello"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("Start = %v, want ErrInvalid", err)
	}
	if _, err := e.m.StartChat(t.Context(), "tester", "MOD", agent.ChatInput{Prompt: "hi"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("StartChat = %v, want ErrInvalid", err)
	}
}

// fakeChecker records what it was asked to check.
type fakeChecker struct{ in *agent.CheckInput }

func (f fakeChecker) Run(_ context.Context, in agent.CheckInput) (model.BranchCheck, error) {
	*f.in = in
	return model.BranchCheck{}, errOffline
}

func TestMergeCheckDefault(t *testing.T) {
	root := t.TempDir()
	custom := fakeChecker{}
	for _, tc := range []struct {
		name string
		cfg  agent.ManagerConfig
		want agent.BranchChecker
	}{
		{"nothing set", agent.ManagerConfig{}, agent.MergeCheck{}},
		{"root", agent.ManagerConfig{Worktrees: agent.Worktrees{Root: root}}, agent.MergeCheck{Dir: filepath.Join(root, ".checks")}},
		{"timeout only", agent.ManagerConfig{Worktrees: agent.Worktrees{Root: root}, MergeCheck: agent.MergeCheck{Timeout: time.Second}},
			agent.MergeCheck{Dir: filepath.Join(root, ".checks"), Timeout: time.Second}},
		{"dir set", agent.ManagerConfig{Worktrees: agent.Worktrees{Root: root}, MergeCheck: agent.MergeCheck{Dir: "/x"}}, agent.MergeCheck{Dir: "/x"}},
		{"other checker", agent.ManagerConfig{Worktrees: agent.Worktrees{Root: root}, MergeCheck: custom}, custom},
	} {
		if got := agent.NewManager(nil, tc.cfg).MergeCheck(); got != tc.want {
			t.Errorf("%s: checker = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestWorktreesCheckAndRemoveEmpty(t *testing.T) {
	ctx := t.Context()
	w := agent.Worktrees{Root: t.TempDir()}
	dir := filepath.Join(w.Root, "mod", "one")
	if err := os.MkdirAll(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := w.Check(ctx, filepath.Join(w.Root, "gone")); err != nil || got != (agent.WorktreeState{}) {
		t.Errorf("missing: %+v, %v", got, err)
	}
	if got, err := w.Check(ctx, dir); err != nil || got != (agent.WorktreeState{Dir: true}) {
		t.Errorf("plain directory: %+v, %v", got, err)
	}
	if tip, err := w.BranchTip(ctx, filepath.Join(w.Root, "gone"), "b"); err != nil || tip != "" {
		t.Errorf("BranchTip of a missing worktree = %q, %v", tip, err)
	}
	git := filepath.Join(dir, ".git")
	if err := os.WriteFile(git, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := w.Check(ctx, dir); err != nil || got != (agent.WorktreeState{Dir: true, Git: true}) {
		t.Errorf("worktree: %+v, %v", got, err)
	}
	if err := w.RemoveEmpty(ctx, dir); !errors.Is(err, store.ErrConflict) {
		t.Errorf("RemoveEmpty with a file = %v, want ErrConflict", err)
	}
	if err := os.Remove(git); err != nil {
		t.Fatal(err)
	}
	if err := w.RemoveEmpty(ctx, dir); err != nil {
		t.Errorf("RemoveEmpty: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("directory is still there: %v", err)
	}
}
