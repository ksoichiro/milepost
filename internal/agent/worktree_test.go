package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo returns a repository with one commit on main.
func newRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "init")
	return repo
}

func TestCreateUsesRootAndPrefix(t *testing.T) {
	repo := newRepo(t)
	root := t.TempDir()
	w := Worktrees{Root: root}
	wt, err := w.Create(context.Background(), repo, "MOD")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(wt.Path)
	if want := filepath.Join(root, "mod", name); wt.Path != want {
		t.Errorf("Path = %q, want %q", wt.Path, want)
	}
	if wt.Branch != name {
		t.Errorf("Branch = %q, want %q", wt.Branch, name)
	}
	if !regexp.MustCompile(`^[a-z]+-[a-z]+$`).MatchString(name) {
		t.Errorf("name %q is not lower-case words", name)
	}
	if head := gitIn(t, repo, "rev-parse", "HEAD"); wt.BaseCommit != head {
		t.Errorf("BaseCommit = %q, want %q", wt.BaseCommit, head)
	}
	if got := gitIn(t, wt.Path, "branch", "--show-current"); got != name {
		t.Errorf("checked out branch = %q", got)
	}
}

func TestCreateRetriesTakenName(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "branch", "taken-name")
	names := []string{"taken-name", "taken-name", "free-name"}
	old := pickName
	t.Cleanup(func() { pickName = old })
	pickName = func() string { n := names[0]; names = names[1:]; return n }
	wt, err := Worktrees{Root: t.TempDir()}.Create(context.Background(), repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if wt.Branch != "free-name" {
		t.Errorf("Branch = %q", wt.Branch)
	}
}

func TestCreateWithoutOrigin(t *testing.T) {
	repo := newRepo(t)
	wt, err := Worktrees{Root: t.TempDir()}.Create(context.Background(), repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if wt.BaseCommit != gitIn(t, repo, "rev-parse", "HEAD") {
		t.Errorf("BaseCommit = %q", wt.BaseCommit)
	}
}

func TestCreateBasesOnOriginHead(t *testing.T) {
	origin := newRepo(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, origin, "clone", "-q", origin, clone)
	// A commit that only the clone's HEAD has must not be the base.
	if err := os.WriteFile(filepath.Join(clone, "local.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-q", "-m", "local")
	wt, err := Worktrees{Root: t.TempDir()}.Create(context.Background(), clone, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if want := gitIn(t, origin, "rev-parse", "HEAD"); wt.BaseCommit != want {
		t.Errorf("BaseCommit = %q, want origin's %q", wt.BaseCommit, want)
	}
}

func TestRecreateAddsSuffix(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(ctx, repo, wt.Path, wt.Branch, false); err != nil {
		t.Fatal(err)
	}
	r, err := w.Recreate(ctx, repo, wt.Path, wt.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Path != wt.Path || r.Branch != wt.Branch+"-2" {
		t.Errorf("Recreate = %+v", r)
	}
	if err := w.Remove(ctx, repo, r.Path, r.Branch, false); err != nil {
		t.Fatal(err)
	}
	r, err = w.Recreate(ctx, repo, wt.Path, r.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Branch != wt.Branch+"-3" {
		t.Errorf("second Recreate branch = %q", r.Branch)
	}
}

func TestRemoveDirtyKeeps(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(ctx, repo, wt.Path, wt.Branch, true); !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("Remove = %v, want ErrWorktreeDirty", err)
	}
	if _, err := os.Stat(wt.Path); err != nil {
		t.Errorf("directory is gone: %v", err)
	}
	gitIn(t, repo, "rev-parse", "--verify", wt.Branch) // the branch stays too
}

func TestRemoveCleanDeletesBranch(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(ctx, repo, wt.Path, wt.Branch, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Errorf("directory remains: %v", err)
	}
	if out, _ := exec.Command("git", "-C", repo, "rev-parse", "--verify", "-q", "refs/heads/"+wt.Branch).Output(); len(out) != 0 {
		t.Error("branch remains")
	}
}

func TestChangesIncludesUntracked(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(wt.Path, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "changed\n")
	write("b.txt", "committed\n")
	gitIn(t, wt.Path, "add", "b.txt")
	gitIn(t, wt.Path, "commit", "-q", "-m", "b")
	write("c.txt", "untracked\n")
	got, err := w.Changes(ctx, wt.Path, wt.BaseCommit)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a.txt": "M", "b.txt": "A", "c.txt": "?"}
	if len(got) != len(want) {
		t.Fatalf("Changes = %+v", got)
	}
	for _, c := range got {
		if want[c.Path] != c.Status {
			t.Errorf("%s = %q, want %q", c.Path, c.Status, want[c.Path])
		}
	}
}

func TestRemoveMergedKeepsBranchWithCommitsAfterMerge(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "work")
	gitIn(t, repo, "merge", "-q", "--no-ff", "-m", "merge", wt.Branch)
	// A commit that lands after the merge is not in main.
	if err := os.WriteFile(filepath.Join(wt.Path, "late.txt"), []byte("l\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "late")

	if err := w.RemoveMerged(ctx, repo, wt.Path, wt.Branch, "main"); err != nil {
		t.Fatal(err)
	}
	if exists(wt.Path) {
		t.Error("worktree was not removed")
	}
	if !w.branchExists(ctx, repo, wt.Branch) {
		t.Error("branch with a commit after the merge was deleted")
	}
}

func TestRemoveMergedDeletesContainedBranch(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "work")
	gitIn(t, repo, "merge", "-q", "--no-ff", "-m", "merge", wt.Branch)

	if err := w.RemoveMerged(ctx, repo, wt.Path, wt.Branch, "main"); err != nil {
		t.Fatal(err)
	}
	if w.branchExists(ctx, repo, wt.Branch) {
		t.Error("merged branch was kept")
	}
}

func TestCreateFromBranchTipOrSHA(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "switch", "-q", "-c", "prereq")
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "prereq work")
	tip := gitIn(t, repo, "rev-parse", "HEAD")
	gitIn(t, repo, "switch", "-q", "main")
	w := Worktrees{Root: t.TempDir()}

	wt, err := w.CreateFrom(context.Background(), repo, "MOD", Base{Branch: "prereq", SHA: "0000000"})
	if err != nil {
		t.Fatal(err)
	}
	if wt.BaseCommit != tip {
		t.Errorf("BaseCommit = %q, want the branch tip %q", wt.BaseCommit, tip)
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "b.txt")); err != nil {
		t.Errorf("the prerequisite's file is missing in the worktree: %v", err)
	}

	// The branch is gone: the recorded SHA still names the commit.
	gitIn(t, repo, "branch", "-q", "-D", "prereq")
	wt, err = w.CreateFrom(context.Background(), repo, "MOD", Base{Branch: "prereq", SHA: tip})
	if err != nil || wt.BaseCommit != tip {
		t.Errorf("from SHA = %+v, %v; want base %s", wt, err, tip)
	}
	if _, err := w.CreateFrom(context.Background(), repo, "MOD", Base{Branch: "prereq", SHA: "deadbeef"}); err == nil {
		t.Error("an unknown base created a worktree")
	}
}

func TestRemovePRMergedKeepsBranchWithUnpushedCommits(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "work")
	head := gitIn(t, wt.Path, "rev-parse", "HEAD")
	// A commit that never reached the pull request.
	if err := os.WriteFile(filepath.Join(wt.Path, "late.txt"), []byte("l\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "unpushed")

	if err := w.RemovePRMerged(ctx, repo, wt.Path, wt.Branch, head); err != nil {
		t.Fatal(err)
	}
	if exists(wt.Path) {
		t.Error("worktree was not removed")
	}
	if !w.branchExists(ctx, repo, wt.Branch) {
		t.Error("branch with a commit outside the PR head was deleted")
	}
}

func TestRemovePRMergedDeletesBranchAtPRHead(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "work")
	head := gitIn(t, wt.Path, "rev-parse", "HEAD")

	if err := w.RemovePRMerged(ctx, repo, wt.Path, wt.Branch, head); err != nil {
		t.Fatal(err)
	}
	if w.branchExists(ctx, repo, wt.Branch) {
		t.Error("branch at the PR head was kept")
	}
}

func TestRemovePRMergedKeepsBranchWithoutHead(t *testing.T) {
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, head := range []string{"", "0123456789012345678901234567890123456789"} {
		if err := w.RemovePRMerged(ctx, repo, wt.Path, wt.Branch, head); err != nil {
			t.Fatal(err)
		}
		if !w.branchExists(ctx, repo, wt.Branch) {
			t.Fatalf("branch was deleted with unusable head %q", head)
		}
		if _, err := w.Recreate(ctx, repo, wt.Path, wt.Branch); err != nil {
			t.Fatal(err)
		}
	}
}
