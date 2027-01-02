package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/gitenv/gitenvtest"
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

func TestCreateNamesDirectoryAfterTask(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	root := t.TempDir()
	w := Worktrees{Root: root}
	wt, err := w.Create(context.Background(), repo, "MOD-7")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "mod", "mod-7"); wt.Path != want {
		t.Errorf("Path = %q, want %q", wt.Path, want)
	}
	// The branch reaches the remote, so it carries no task ID.
	if !regexp.MustCompile(`^[a-z]+-[a-z]+$`).MatchString(wt.Branch) {
		t.Errorf("branch %q is not lower-case words", wt.Branch)
	}
	if head := gitIn(t, repo, "rev-parse", "HEAD"); wt.BaseCommit != head {
		t.Errorf("BaseCommit = %q, want %q", wt.BaseCommit, head)
	}
	if got := gitIn(t, wt.Path, "branch", "--show-current"); got != wt.Branch {
		t.Errorf("checked out branch = %q", got)
	}
}

func TestCreateSuffixesTakenDirectory(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	first, err := w.Create(context.Background(), repo, "MOD-7")
	if err != nil {
		t.Fatal(err)
	}
	// A directory left behind that is no worktree counts as taken too.
	if err := os.MkdirAll(first.Path+"-2", 0o755); err != nil {
		t.Fatal(err)
	}
	second, err := w.Create(context.Background(), repo, "MOD-7")
	if err != nil {
		t.Fatal(err)
	}
	if want := first.Path + "-3"; second.Path != want {
		t.Errorf("Path = %q, want %q", second.Path, want)
	}
	if second.Branch == first.Branch {
		t.Errorf("both worktrees are on branch %q", first.Branch)
	}
}

// A directory removed with rm -rf leaves its registration in git, which would
// refuse a new worktree at the same path.
func TestCreateAfterDirectoryRemovedByHand(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	first, err := w.Create(context.Background(), repo, "MOD-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(first.Path); err != nil {
		t.Fatal(err)
	}
	second, err := w.Create(context.Background(), repo, "MOD-7")
	if err != nil {
		t.Fatal(err)
	}
	if second.Path != first.Path {
		t.Errorf("Path = %q, want %q", second.Path, first.Path)
	}
}

func TestCreateRejectsInvalidTask(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	if _, err := (Worktrees{Root: t.TempDir()}).Create(context.Background(), repo, "MOD"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestCreateRetriesTakenBranch(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "branch", "taken-name")
	names := []string{"taken-name", "taken-name", "free-name"}
	old := pickName
	t.Cleanup(func() { pickName = old })
	pickName = func() string { n := names[0]; names = names[1:]; return n }
	root := t.TempDir()
	wt, err := Worktrees{Root: root}.Create(context.Background(), repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if wt.Branch != "free-name" {
		t.Errorf("Branch = %q", wt.Branch)
	}
	// A taken branch does not move the directory to a suffix.
	if want := filepath.Join(root, "mod", "mod-1"); wt.Path != want {
		t.Errorf("Path = %q, want %q", wt.Path, want)
	}
}

func TestCreateWithoutOrigin(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	wt, err := Worktrees{Root: t.TempDir()}.Create(context.Background(), repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if wt.BaseCommit != gitIn(t, repo, "rev-parse", "HEAD") {
		t.Errorf("BaseCommit = %q", wt.BaseCommit)
	}
}

func TestCreateBasesOnOriginHead(t *testing.T) {
	t.Parallel()
	origin := newRepo(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, origin, "clone", "-q", origin, clone)
	// A commit that only the clone's HEAD has must not be the base.
	if err := os.WriteFile(filepath.Join(clone, "local.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-q", "-m", "local")
	wt, err := Worktrees{Root: t.TempDir()}.Create(context.Background(), clone, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := gitIn(t, origin, "rev-parse", "HEAD"); wt.BaseCommit != want {
		t.Errorf("BaseCommit = %q, want origin's %q", wt.BaseCommit, want)
	}
}

func TestRecreateAddsSuffix(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(ctx, repo, wt.Path, wt.Branch, false); err != nil {
		t.Fatal(err)
	}
	r, _, err := w.Recreate(ctx, repo, wt.Path, wt.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Path != wt.Path || r.Branch != wt.Branch+"-2" {
		t.Errorf("Recreate = %+v", r)
	}
	if err := w.Remove(ctx, repo, r.Path, r.Branch, false); err != nil {
		t.Fatal(err)
	}
	r, _, err = w.Recreate(ctx, repo, wt.Path, r.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Branch != wt.Branch+"-3" {
		t.Errorf("second Recreate branch = %q", r.Branch)
	}
}

func TestRemoveDirtyKeeps(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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

func TestFilesListsTheWholeWorktree(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := t.Context()
	wt, err := w.Create(ctx, repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		t.Helper()
		p := filepath.Join(wt.Path, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "secret.txt\n")
	write("dir/gone.txt", "gone\n")
	write("dir/日本 語.txt", "kept\n")
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "files")
	if err := os.Remove(filepath.Join(wt.Path, "dir/gone.txt")); err != nil {
		t.Fatal(err)
	}
	write("secret.txt", "ignored\n")
	write("new\nline.txt", "untracked\n")
	if err := os.Symlink("a.txt", filepath.Join(wt.Path, "link")); err != nil {
		t.Fatal(err)
	}
	// A repository inside the worktree is one entry to git, a directory.
	gitIn(t, wt.Path, "init", "-q", "nested")
	write("nested/inner.txt", "inner\n")

	got, err := w.Files(ctx, wt.Path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "a.txt", "dir/日本 語.txt", "link", "new\nline.txt"}
	if !slices.Equal(got.Files, want) || got.Truncated {
		t.Errorf("Files = %q, truncated %v, want %q", got.Files, got.Truncated, want)
	}
	if _, err := w.Files(ctx, filepath.Join(wt.Path, "none")); err == nil {
		t.Error("no error for a directory that is not there")
	}
}

// An unmerged file has up to three entries in the index.
func TestFilesListsAnUnmergedFileOnce(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	commit := func(s string) {
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, repo, "commit", "-q", "-am", s)
	}
	gitIn(t, repo, "checkout", "-q", "-b", "side")
	commit("side")
	gitIn(t, repo, "checkout", "-q", "-")
	commit("main")
	w := Worktrees{}
	if _, err := w.git(t.Context(), repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "merge", "side"); err == nil {
		t.Fatal("the merge has no conflict")
	}
	got, err := w.Files(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Files, []string{"a.txt"}) {
		t.Errorf("Files = %q", got.Files)
	}
}

func TestCutFiles(t *testing.T) {
	t.Parallel()
	all := []string{"aa", "bb", "cc"}
	for _, tc := range []struct {
		name         string
		count, bytes int
		want         int
	}{
		{"all fit", 3, 6, 3},
		{"too many", 2, 100, 2},
		{"too long", 100, 5, 2},
	} {
		got := cutFiles(all, tc.count, tc.bytes)
		if !slices.Equal(got.Files, all[:tc.want]) || got.Truncated != (tc.want < len(all)) {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

func TestRemoveMergedKeepsBranchWithCommitsAfterMerge(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
	t.Parallel()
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

	wt, err := w.CreateFrom(context.Background(), repo, "MOD-1", Base{Branch: "prereq", SHA: "0000000"})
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
	wt, err = w.CreateFrom(context.Background(), repo, "MOD-1", Base{Branch: "prereq", SHA: tip})
	if err != nil || wt.BaseCommit != tip {
		t.Errorf("from SHA = %+v, %v; want base %s", wt, err, tip)
	}
	if _, err := w.CreateFrom(context.Background(), repo, "MOD-1", Base{Branch: "prereq", SHA: "deadbeef"}); err == nil {
		t.Error("an unknown base created a worktree")
	}
}

func TestRemovePRMergedKeepsBranchWithUnpushedCommits(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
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
		if _, _, err := w.Recreate(ctx, repo, wt.Path, wt.Branch); err != nil {
			t.Fatal(err)
		}
	}
}

// A branch or path that starts with "-" must reach git as an operand, never
// as an option: "--output=<file>" in a diff base would write a file.
func TestRemoveTreatsDashNamesAsOperands(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	dash := filepath.Join(t.TempDir(), "-wt")
	if err := os.MkdirAll(dash, 0o755); err != nil {
		t.Fatal(err)
	}
	// The path exists but is no worktree, so removal fails, as a plain error.
	err := w.RemoveForce(context.Background(), repo, dash, "-D")
	if err == nil || strings.Contains(err.Error(), "unknown switch") || strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("RemoveForce err = %v", err)
	}
	gitIn(t, repo, "branch", "keep")
	if err := w.RemoveForce(context.Background(), repo, filepath.Join(t.TempDir(), "gone"), "--help"); err != nil {
		t.Fatalf("RemoveForce of a missing --help branch: %v", err)
	}
	if got := gitIn(t, repo, "branch", "--list", "keep"); got == "" {
		t.Error("branch keep was deleted")
	}
}

func TestChangesTreatsDashBaseAsOperand(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	out := filepath.Join(t.TempDir(), "out.txt")
	_, err := Worktrees{}.Changes(context.Background(), repo, "--output="+out)
	if err == nil {
		t.Fatal("expected an error for an unknown revision")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Error("the base was taken as the --output option")
	}
}

// A grandchild that keeps stdout open must not keep git() waiting past the
// context deadline plus WaitDelay.
func TestGitReturnsWhenGrandchildHoldsPipe(t *testing.T) {
	dir := t.TempDir()
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 30 &\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _ = Worktrees{}.git(ctx, dir, "fetch", "origin")
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("git took %v to return", d)
	}
}

// When worktree add fails because the name was taken in the meantime, the
// next name is tried. Other failures are returned at once.
func TestCreateRetriesWhenWorktreeAddCollides(t *testing.T) {
	repo := newRepo(t)
	names := []string{"racy-name", "free-name"}
	old := pickName
	t.Cleanup(func() { pickName = old })
	pickName = func() string { n := names[0]; names = names[1:]; return n }
	adds := 0
	w := Worktrees{Root: t.TempDir()}
	w.Git = func(ctx context.Context, dir string, args ...string) (string, error) {
		if len(args) > 1 && args[0] == "worktree" && args[1] == "add" {
			adds++
			if adds == 1 {
				// Another session took the name between the check and the add.
				gitIn(t, repo, "branch", "racy-name")
				return "", errors.New("fatal: a branch named 'racy-name' already exists")
			}
		}
		return Worktrees{}.git(ctx, dir, args...)
	}
	wt, err := w.Create(context.Background(), repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if wt.Branch != "free-name" || adds != 2 {
		t.Errorf("Branch = %q, adds = %d", wt.Branch, adds)
	}
}

// When worktree add fails because the directory was made in the meantime,
// the next suffix is tried with the same branch name.
func TestCreateRetriesWhenWorktreeDirectoryAppears(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	root := t.TempDir()
	adds := 0
	w := Worktrees{Root: root}
	w.Git = func(ctx context.Context, dir string, args ...string) (string, error) {
		if len(args) > 1 && args[0] == "worktree" && args[1] == "add" {
			adds++
			if adds == 1 {
				if err := os.MkdirAll(filepath.Join(root, "mod", "mod-1"), 0o755); err != nil {
					t.Fatal(err)
				}
				return "", errors.New("fatal: already exists")
			}
		}
		return Worktrees{}.git(ctx, dir, args...)
	}
	wt, err := w.Create(context.Background(), repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "mod", "mod-1-2"); wt.Path != want || adds != 2 {
		t.Errorf("Path = %q, adds = %d, want %q", wt.Path, adds, want)
	}
}

func TestCreateReturnsOtherWorktreeAddFailure(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	adds := 0
	w := Worktrees{Root: t.TempDir()}
	w.Git = func(ctx context.Context, dir string, args ...string) (string, error) {
		if len(args) > 1 && args[0] == "worktree" && args[1] == "add" {
			adds++
			return "", errors.New("fatal: permission denied")
		}
		return Worktrees{}.git(ctx, dir, args...)
	}
	if _, err := w.Create(context.Background(), repo, "mod-1"); err == nil {
		t.Fatal("expected an error")
	}
	if adds != 1 {
		t.Errorf("adds = %d, want 1", adds)
	}
}

// newWorktreeWithSubmodule returns a repository that has the submodule "sub",
// and a worktree of it with the submodule initialized. git refuses to remove
// such a worktree without --force, even when nothing changed.
func newWorktreeWithSubmodule(t *testing.T) (repo string, w Worktrees, wt Worktree) {
	t.Helper()
	sub := newRepo(t)
	repo = newRepo(t)
	gitIn(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	gitIn(t, repo, "commit", "-q", "-m", "add sub")
	w = Worktrees{Root: t.TempDir()}
	wt, err := w.Create(context.Background(), repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt.Path, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "-q")
	return repo, w, wt
}

func TestRemoveCleanWorktreeWithSubmodule(t *testing.T) {
	t.Parallel()
	repo, w, wt := newWorktreeWithSubmodule(t)
	if err := w.Remove(context.Background(), repo, wt.Path, wt.Branch, true); err != nil {
		t.Fatalf("Remove = %v", err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Errorf("directory remains: %v", err)
	}
}

func TestRemoveKeepsWorktreeWithDirtySubmodule(t *testing.T) {
	t.Parallel()
	for _, ignoreAll := range []bool{false, true} {
		name := "default"
		if ignoreAll {
			name = "ignore=all"
		}
		t.Run(name, func(t *testing.T) {
			repo, w, wt := newWorktreeWithSubmodule(t)
			if ignoreAll {
				gitIn(t, repo, "config", "submodule.sub.ignore", "all")
			}
			if err := os.WriteFile(filepath.Join(wt.Path, "sub", "a.txt"), []byte("changed\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := w.Remove(context.Background(), repo, wt.Path, wt.Branch, true); !errors.Is(err, ErrWorktreeDirty) {
				t.Fatalf("Remove = %v, want ErrWorktreeDirty", err)
			}
			if _, err := os.Stat(wt.Path); err != nil {
				t.Errorf("directory is gone: %v", err)
			}
		})
	}
}

// The submodule's git directory lives inside the worktree's admin directory
// and goes with it, so what only that directory holds must keep the worktree.
func TestRemoveKeepsWorktreeWithSubmoduleOnlyWork(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T, subDir string){
		"stash": func(t *testing.T, subDir string) {
			if err := os.WriteFile(filepath.Join(subDir, "a.txt"), []byte("wip\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitIn(t, subDir, "stash", "push", "-q")
		},
		"unpushed branch": func(t *testing.T, subDir string) {
			gitIn(t, subDir, "checkout", "-q", "-b", "topic")
			gitIn(t, subDir, "commit", "-q", "--allow-empty", "-m", "local work")
			gitIn(t, subDir, "checkout", "-q", "--detach", "HEAD~1")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			repo, w, wt := newWorktreeWithSubmodule(t)
			setup(t, filepath.Join(wt.Path, "sub"))
			if err := w.Remove(context.Background(), repo, wt.Path, wt.Branch, true); !errors.Is(err, ErrWorktreeDirty) {
				t.Fatalf("Remove = %v, want ErrWorktreeDirty", err)
			}
			if _, err := os.Stat(wt.Path); err != nil {
				t.Errorf("directory is gone: %v", err)
			}
		})
	}
}

func TestFileDiff(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(wt.Path, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "changed\n")
	write("c.txt", "untracked\n")
	write("b.txt", "committed\n")
	gitIn(t, wt.Path, "add", "b.txt")
	gitIn(t, wt.Path, "commit", "-q", "-m", "b")

	status, diff, err := w.FileDiff(ctx, wt.Path, wt.BaseCommit, "a.txt")
	if err != nil || status != "M" || !strings.Contains(diff, "@@") || !strings.Contains(diff, "+changed") {
		t.Errorf("a.txt = %q %q %v", status, diff, err)
	}
	status, diff, err = w.FileDiff(ctx, wt.Path, wt.BaseCommit, "b.txt")
	if err != nil || status != "A" || !strings.Contains(diff, "+committed") {
		t.Errorf("b.txt = %q %q %v", status, diff, err)
	}
	// An untracked file has no patch: every line is new.
	status, diff, err = w.FileDiff(ctx, wt.Path, wt.BaseCommit, "c.txt")
	if err != nil || status != "?" || diff != "" {
		t.Errorf("c.txt = %q %q %v", status, diff, err)
	}
	status, diff, err = w.FileDiff(ctx, wt.Path, wt.BaseCommit, "nothing.txt")
	if err != nil || status != "" || diff != "" {
		t.Errorf("nothing.txt = %q %q %v", status, diff, err)
	}
}

// changesRepo is a worktree with one file of every kind of change against its
// base: modified, renamed with an edit, deleted, binary, added and untracked.
func changesRepo(t *testing.T) (Worktrees, Worktree) {
	t.Helper()
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "old.txt"), strings.Repeat("same line\n", 20))
	writeFile(t, filepath.Join(repo, "gone.txt"), "one\ntwo\n")
	writeFile(t, filepath.Join(repo, "data.bin"), "a\x00b")
	writeFile(t, filepath.Join(repo, "gone.bin"), "c\x00d")
	writeFile(t, filepath.Join(repo, "huge.txt"), strings.Repeat("x\n", MaxFileBytes))
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "files")
	w := Worktrees{Root: t.TempDir()}
	wt, err := w.Create(context.Background(), repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt.Path, "a.txt"), "b\nc\n")
	gitIn(t, wt.Path, "mv", "old.txt", "new name.txt")
	writeFile(t, filepath.Join(wt.Path, "new name.txt"), strings.Repeat("same line\n", 20)+"more\n")
	gitIn(t, wt.Path, "rm", "-q", "gone.txt", "gone.bin", "huge.txt")
	writeFile(t, filepath.Join(wt.Path, "data.bin"), "a\x00c")
	writeFile(t, filepath.Join(wt.Path, "fresh.txt"), "1\n2\n3")
	return w, wt
}

func changeOf(t *testing.T, changes []Change, path string) Change {
	t.Helper()
	var found []Change
	for _, c := range changes {
		if c.Path == path {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d changes of %s in %+v, want 1", len(found), path, changes)
	}
	return found[0]
}

func TestChangesCountsLinesAndFindsRenames(t *testing.T) {
	t.Parallel()
	w, wt := changesRepo(t)
	got, err := w.Changes(context.Background(), wt.Path, wt.BaseCommit)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 7 {
		t.Errorf("%d changes, want 7: %+v", len(got), got)
	}
	n := func(v *int) int {
		if v == nil {
			return -1
		}
		return *v
	}
	for _, tc := range []struct {
		path, status, old string
		add, del          int
		binary            bool
	}{
		{"a.txt", "M", "", 2, 1, false},
		{"new name.txt", "R", "old.txt", 1, 0, false},
		{"gone.txt", "D", "", 0, 2, false},
		{"gone.bin", "D", "", -1, -1, true},
		{"data.bin", "M", "", -1, -1, true},
		{"fresh.txt", "?", "", 3, 0, false},
	} {
		c := changeOf(t, got, tc.path)
		if c.Status != tc.status || c.OldPath != tc.old || n(c.Additions) != tc.add || n(c.Deletions) != tc.del || c.Binary != tc.binary {
			t.Errorf("%s = %+v (+%d -%d), want %+v", tc.path, c, n(c.Additions), n(c.Deletions), tc)
		}
		if c.Digest == "" {
			t.Errorf("%s has no digest", tc.path)
		}
	}
}

func TestChangesDigestFollowsTheContent(t *testing.T) {
	t.Parallel()
	w, wt := changesRepo(t)
	if err := os.Symlink("/etc/hosts", filepath.Join(wt.Path, "link")); err != nil {
		t.Fatal(err)
	}
	read := func() []Change {
		got, err := w.Changes(context.Background(), wt.Path, wt.BaseCommit)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first, again := read(), read()
	for _, path := range []string{"a.txt", "fresh.txt", "link", "gone.txt"} {
		if a, b := changeOf(t, first, path).Digest, changeOf(t, again, path).Digest; a != b || a == "" {
			t.Errorf("%s: digest %q then %q without an edit", path, a, b)
		}
	}
	// A link is not followed, so nothing outside the worktree is counted.
	if c := changeOf(t, first, "link"); c.Additions != nil {
		t.Errorf("link has a line count: %+v", c)
	}
	writeFile(t, filepath.Join(wt.Path, "a.txt"), "b\nd\n")
	after := read()
	if changeOf(t, after, "a.txt").Digest == changeOf(t, first, "a.txt").Digest {
		t.Error("an edit kept the digest of a.txt")
	}
	if changeOf(t, after, "fresh.txt").Digest != changeOf(t, first, "fresh.txt").Digest {
		t.Error("an edit of a.txt moved the digest of fresh.txt")
	}
}

// A file removed from the index but left on disk is both deleted and untracked
// to git. The list holds it once.
func TestChangesListsAnUnindexedFileOnce(t *testing.T) {
	t.Parallel()
	w, wt := changesRepo(t)
	gitIn(t, wt.Path, "rm", "-q", "--cached", "-f", "a.txt")
	got, err := w.Changes(context.Background(), wt.Path, wt.BaseCommit)
	if err != nil {
		t.Fatal(err)
	}
	if c := changeOf(t, got, "a.txt"); c.Status != "?" {
		t.Errorf("a.txt = %+v, want ?", c)
	}
	if status, diff, err := w.FileDiff(context.Background(), wt.Path, wt.BaseCommit, "a.txt"); status != "?" || diff != "" || err != nil {
		t.Errorf("FileDiff = %q %q %v", status, diff, err)
	}
}

func TestFileDiffOfRenamedAndDeletedFiles(t *testing.T) {
	t.Parallel()
	w, wt := changesRepo(t)
	ctx := context.Background()
	status, diff, err := w.FileDiff(ctx, wt.Path, wt.BaseCommit, "new name.txt")
	if err != nil || status != "R" || !strings.Contains(diff, "+more") || strings.Contains(diff, "+same line") {
		t.Errorf("renamed = %q %q %v", status, diff, err)
	}
	status, diff, err = w.FileDiff(ctx, wt.Path, wt.BaseCommit, "gone.txt")
	if err != nil || status != "D" || !strings.Contains(diff, "-one\n-two") {
		t.Errorf("deleted = %q %q %v", status, diff, err)
	}
	// An old version over the limit is not sent.
	status, diff, err = w.FileDiff(ctx, wt.Path, wt.BaseCommit, "huge.txt")
	if err != nil || status != "D" || diff != "" {
		t.Errorf("huge = %q (%d bytes) %v", status, len(diff), err)
	}
}

// Hooks of the agent that ran in a worktree can write into its path again
// right after git removed it. Such a directory is no worktree and must not
// stop the recreate; what it holds goes into the new worktree.
func TestRecreateOverStrayDirectory(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(ctx, repo, wt.Path, wt.Branch, false); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wt.Path, ".remember", "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, ".remember", "now.md"), []byte("memo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, warnings, err := w.Recreate(ctx, repo, wt.Path, wt.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Path != wt.Path || r.Branch != wt.Branch+"-2" || len(warnings) != 0 {
		t.Errorf("Recreate = %+v, %q", r, warnings)
	}
	if got := gitIn(t, r.Path, "branch", "--show-current"); got != r.Branch {
		t.Errorf("checked out branch = %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(r.Path, ".remember", "now.md")); err != nil || string(b) != "memo\n" {
		t.Errorf("moved back file = %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(r.Path, "a.txt")); err != nil || string(b) != "a\n" {
		t.Errorf("checked out file = %q, %v", b, err)
	}
	if left, _ := filepath.Glob(wt.Path + ".stale-*"); len(left) != 0 {
		t.Errorf("moved-aside directory left: %v", left)
	}
}

// An entry of the stray directory whose name a checked out file has stays in
// the moved-aside directory, and a warning names it.
func TestRecreateOverStrayDirectoryKeepsClashes(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(ctx, repo, wt.Path, wt.Branch, false); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wt.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "a.txt"), []byte("stray\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, warnings, err := w.Recreate(ctx, repo, wt.Path, wt.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.Path, "a.txt")); string(b) != "a\n" {
		t.Errorf("checked out a.txt = %q, want the repository's", b)
	}
	left, _ := filepath.Glob(wt.Path + ".stale-*")
	if len(left) != 1 {
		t.Fatalf("moved-aside directories = %v, want one", left)
	}
	if b, _ := os.ReadFile(filepath.Join(left[0], "a.txt")); string(b) != "stray\n" {
		t.Errorf("kept a.txt = %q", b)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], left[0]) {
		t.Errorf("warnings = %q, want one naming %s", warnings, left[0])
	}
}

func TestRecreateRefusesExistingWorktree(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	ctx := context.Background()
	wt, err := w.Create(ctx, repo, "mod-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.Recreate(ctx, repo, wt.Path, wt.Branch); err == nil {
		t.Fatal("Recreate over a worktree succeeded")
	}
}

// A path that cannot be made any more (the worktree root moved with an
// install) falls back to the same name under the current root.
func TestRecreateFallsBackToRoot(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	old := t.TempDir()
	// A file where a parent directory should be: nothing can be made below it.
	blocked := filepath.Join(old, "gone")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	w := Worktrees{Root: root}
	r, _, err := w.Recreate(context.Background(), repo, filepath.Join(blocked, "mod", "brave-otter"), "brave-otter")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "mod", "brave-otter"); r.Path != want {
		t.Errorf("Path = %q, want %q", r.Path, want)
	}
	if got := gitIn(t, r.Path, "branch", "--show-current"); got != "brave-otter-2" {
		t.Errorf("checked out branch = %q", got)
	}
}

// newEmptyRepo returns a repository with no commits.
func newEmptyRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	return repo
}

func TestEnsureInitialCommitMakesReadmeCommit(t *testing.T) {
	t.Parallel()
	repo := newEmptyRepo(t)
	w := Worktrees{Root: t.TempDir()}
	made, err := w.EnsureInitialCommit(t.Context(), repo, "Module", "A module.")
	if err != nil || !made {
		t.Fatalf("EnsureInitialCommit = %v, %v", made, err)
	}
	if got, want := gitIn(t, repo, "show", "HEAD:README.md"), "# Module\n\nA module."; got != want {
		t.Errorf("README.md = %q, want %q", got, want)
	}
	if got := gitIn(t, repo, "log", "-1", "--format=%s"); got != "Initial commit" {
		t.Errorf("subject = %q", got)
	}
	// The worktree can now start from it.
	if _, err := w.Create(t.Context(), repo, "MOD-1"); err != nil {
		t.Fatal(err)
	}
	// A repository with a commit is left alone.
	if made, err := w.EnsureInitialCommit(t.Context(), repo, "Module", ""); err != nil || made {
		t.Errorf("second call = %v, %v", made, err)
	}
}

func TestEnsureInitialCommitKeepsExistingFiles(t *testing.T) {
	t.Parallel()
	repo := newEmptyRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := Worktrees{Root: t.TempDir()}
	if made, err := w.EnsureInitialCommit(t.Context(), repo, "Module", ""); err != nil || !made {
		t.Fatalf("EnsureInitialCommit = %v, %v", made, err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "README.md")); string(got) != "mine\n" {
		t.Errorf("README.md was overwritten: %q", got)
	}
	if got := gitIn(t, repo, "ls-tree", "-r", "--name-only", "HEAD"); got != "" {
		t.Errorf("commit holds files: %q", got)
	}
	if got := gitIn(t, repo, "status", "--short"); !strings.Contains(got, "notes.txt") {
		t.Errorf("status = %q, notes.txt should stay untracked", got)
	}
}

func TestCleanIgnoredKeepsTrackedAndLeavesMainCheckout(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	wt, err := w.Create(context.Background(), repo, "MOD-9")
	if err != nil {
		t.Fatal(err)
	}
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(wt.Path, ".gitignore"), "*.log\ncache/\n")
	gitIn(t, wt.Path, "add", "-f", ".gitignore")
	// Tracked although ignored: git clean -X must not take it.
	write(filepath.Join(wt.Path, "kept.log"), "tracked")
	gitIn(t, wt.Path, "add", "-f", "kept.log")
	write(filepath.Join(wt.Path, "cache", "a b.bin"), strings.Repeat("x", 1000))
	write(filepath.Join(wt.Path, "other.log"), "gone")
	write(filepath.Join(wt.Path, "untracked.txt"), "stay")

	freed, _, err := w.CleanIgnored(context.Background(), wt.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if freed < 1000 {
		t.Errorf("freed = %d, want at least 1000", freed)
	}
	for _, p := range []string{"cache", "other.log"} {
		if exists(filepath.Join(wt.Path, p)) {
			t.Errorf("%s is still there", p)
		}
	}
	for _, p := range []string{"kept.log", "untracked.txt", ".gitignore", "a.txt"} {
		if !exists(filepath.Join(wt.Path, p)) {
			t.Errorf("%s was removed", p)
		}
	}

	// The main checkout (a .git directory) is never cleaned.
	write(filepath.Join(repo, ".gitignore"), "*.log\n")
	write(filepath.Join(repo, "main.log"), "stay")
	if freed, _, err := w.CleanIgnored(context.Background(), repo, nil); err != nil || freed != 0 || !exists(filepath.Join(repo, "main.log")) {
		t.Errorf("main checkout: freed = %d, err = %v", freed, err)
	}
}

func TestCleanIgnoredDoesNotCountLocalFiles(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	w := Worktrees{Root: t.TempDir()}
	wt, err := w.Create(context.Background(), repo, "MOD-10")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, ".gitignore"), []byte("local.cfg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "local.cfg"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Only the local file is ignored: nothing to report, or the cleanup would
	// repeat after every restart.
	if freed, found, err := w.CleanIgnored(context.Background(), wt.Path, []string{"local.cfg"}); err != nil || found || freed != 0 {
		t.Errorf("freed = %d, found = %v, err = %v", freed, found, err)
	}
}

// The initial commit is signed with a gpg that only the login shell's PATH
// finds, as under launchd.
func TestEnsureInitialCommitSignsWithLoginPath(t *testing.T) {
	t.Parallel()
	signing := func() string {
		repo := newEmptyRepo(t)
		for _, kv := range gitenvtest.SigningConfig {
			gitIn(t, repo, "config", kv[0], kv[1])
		}
		return repo
	}
	w := Worktrees{Root: t.TempDir()}
	if _, err := w.EnsureInitialCommit(t.Context(), signing(), "Module", ""); err == nil || !strings.Contains(err.Error(), gitenvtest.GPGProgram) {
		t.Fatalf("EnsureInitialCommit without the login PATH err = %v, want the missing %s", err, gitenvtest.GPGProgram)
	}

	gitenvtest.UseLoginPath(t)
	repo := signing()
	if made, err := w.EnsureInitialCommit(t.Context(), repo, "Module", ""); err != nil || !made {
		t.Fatalf("EnsureInitialCommit = %v, %v", made, err)
	}
	if c := gitIn(t, repo, "cat-file", "commit", "HEAD"); !strings.Contains(c, "gpgsig ") {
		t.Errorf("initial commit is not signed:\n%s", c)
	}
}
