package gitstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// repo is a throwaway git repository with main checked out.
type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	// Keep the developer's global git config (signing, hooks) out of the tests.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.email", "t@example.com")
	r.git("config", "user.name", "t")
	r.git("config", "commit.gpgsign", "false")
	r.commit("base")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) commit(msg string) string {
	r.t.Helper()
	name := strings.ReplaceAll(msg, " ", "-")
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(msg), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", name)
	r.git("commit", "-q", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

// feature creates a branch with one commit and returns to main.
func (r *repo) feature(name string) string {
	r.t.Helper()
	r.git("checkout", "-q", "-b", name)
	sha := r.commit(name + " work")
	r.git("checkout", "-q", "main")
	return sha
}

func (r *repo) eval(branch, sha string) model.BranchMerge {
	return Git{}.Evaluate(context.Background(), r.dir, branch, sha)
}

func TestUnmergedBranch(t *testing.T) {
	r := newRepo(t)
	tip := r.feature("feat")
	got := r.eval("feat", "")
	if got.Stage != model.BranchStageBranch || got.Tip != tip || !got.Known || got.Error != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestFreshBranchAtMainIsNotMerged(t *testing.T) {
	r := newRepo(t)
	r.git("branch", "fresh")
	got := r.eval("fresh", "")
	if got.Stage != model.BranchStageBranch || !got.Known {
		t.Fatalf("got %+v", got)
	}
}

func TestMergedAndPushed(t *testing.T) {
	r := newRepo(t)
	tip := r.feature("feat")
	r.git("merge", "-q", "--no-ff", "--no-edit", "feat")
	merge := r.git("rev-parse", "HEAD")

	got := r.eval("feat", "")
	if got.Stage != model.BranchStageMerged || got.MergeCommit != merge || got.Tip != tip {
		t.Fatalf("merged: got %+v", got)
	}

	// origin/main exists but is behind the merge: still merged.
	r.git("update-ref", "refs/remotes/origin/main", "HEAD~1")
	if got := r.eval("feat", ""); got.Stage != model.BranchStageMerged {
		t.Fatalf("behind origin: got %+v", got)
	}

	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	if got := r.eval("feat", ""); got.Stage != model.BranchStagePushed || got.MergeCommit != merge {
		t.Fatalf("pushed: got %+v", got)
	}
}

func TestDeletedBranchUsesRecordedSHA(t *testing.T) {
	r := newRepo(t)
	tip := r.feature("feat")
	r.git("merge", "-q", "--no-ff", "--no-edit", "feat")
	r.git("branch", "-D", "feat")

	got := r.eval("feat", tip)
	if got.Stage != model.BranchStageMerged || got.Tip != tip || !got.Known {
		t.Fatalf("got %+v", got)
	}
	if got := r.eval("feat", ""); got.Known || got.Stage != model.BranchStageBranch {
		t.Fatalf("no tip: got %+v", got)
	}
	if got := r.eval("feat", strings.Repeat("a", 40)); got.Known || got.Stage != model.BranchStageBranch {
		t.Fatalf("unknown sha: got %+v", got)
	}
}

func TestSquashStaysBranch(t *testing.T) {
	r := newRepo(t)
	r.feature("feat")
	r.git("merge", "-q", "--squash", "feat")
	r.git("commit", "-q", "-m", "squashed")
	if got := r.eval("feat", ""); got.Stage != model.BranchStageBranch || got.Error != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestFastForwardStaysBranch(t *testing.T) {
	r := newRepo(t)
	r.feature("feat")
	r.git("merge", "-q", "--ff-only", "feat")
	if got := r.eval("feat", ""); got.Stage != model.BranchStageBranch {
		t.Fatalf("got %+v", got)
	}
}

func TestOtherBranchMergeDoesNotCount(t *testing.T) {
	r := newRepo(t)
	r.feature("one")
	r.feature("two")
	r.git("merge", "-q", "--no-ff", "--no-edit", "two")
	if got := r.eval("one", ""); got.Stage != model.BranchStageBranch {
		t.Fatalf("one: got %+v", got)
	}
	if got := r.eval("two", ""); got.Stage != model.BranchStageMerged {
		t.Fatalf("two: got %+v", got)
	}
}

func TestErrorPaths(t *testing.T) {
	t.Run("no repo path", func(t *testing.T) {
		got := Git{}.Evaluate(context.Background(), "", "feat", "")
		if got.Stage != model.BranchStageBranch || got.Error == "" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("not a repository", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		got := Git{}.Evaluate(context.Background(), t.TempDir(), "feat", strings.Repeat("a", 40))
		if got.Stage != model.BranchStageBranch || got.Known {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("missing main", func(t *testing.T) {
		r := newRepo(t)
		r.feature("feat")
		r.git("branch", "-m", "main", "trunk")
		got := r.eval("feat", "")
		if got.Stage != model.BranchStageBranch || got.Error == "" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("non hex sha", func(t *testing.T) {
		r := newRepo(t)
		got := r.eval("gone", "--output=x")
		if got.Stage != model.BranchStageBranch || got.Error == "" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		r := newRepo(t)
		r.feature("feat")
		got := Git{Timeout: time.Nanosecond}.Evaluate(context.Background(), r.dir, "feat", "")
		if got.Stage != model.BranchStageBranch || !strings.Contains(got.Error, "timed out") {
			t.Fatalf("got %+v", got)
		}
	})
}

// sideMerges adds n merges of throwaway side commits to main without checkouts.
func (r *repo) sideMerges(n int) {
	r.t.Helper()
	tree := r.git("rev-parse", "HEAD^{tree}")
	base := r.git("rev-parse", "HEAD")
	for i := 0; i < n; i++ {
		side := r.git("commit-tree", tree, "-p", base, "-m", "side")
		head := r.git("rev-parse", "main")
		merge := r.git("commit-tree", tree, "-p", head, "-p", side, "-m", "merge")
		r.git("update-ref", "refs/heads/main", merge)
	}
}

func TestMergeAmongManyOtherMerges(t *testing.T) {
	r := newRepo(t)
	tip := r.feature("feat")
	r.git("merge", "-q", "--no-ff", "--no-edit", "feat")
	merge := r.git("rev-parse", "HEAD")
	r.sideMerges(maxMerges - 1)
	got := r.eval("feat", "")
	if got.Stage != model.BranchStageMerged || got.MergeCommit != merge || got.Tip != tip || got.Error != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestTooManyMergesGivesUp(t *testing.T) {
	r := newRepo(t)
	r.git("branch", "fresh")
	// Every merge descends from the base that fresh points at, none merges it.
	r.sideMerges(maxMerges + 1)
	got := r.eval("fresh", "")
	if got.Stage != model.BranchStageBranch || !strings.Contains(got.Error, "gave up") {
		t.Fatalf("got %+v", got)
	}
}

func TestOverallDeadline(t *testing.T) {
	r := newRepo(t)
	r.feature("feat")
	got := Git{Deadline: time.Nanosecond}.Evaluate(context.Background(), r.dir, "feat", "")
	if got.Stage != model.BranchStageBranch || !strings.Contains(got.Error, "timed out") {
		t.Fatalf("got %+v", got)
	}
}

func listed(t *testing.T, r *repo) map[string]Branch {
	t.Helper()
	res := Git{}.List(context.Background(), r.dir, ListPage{Limit: 100})
	if res.Error != "" {
		t.Fatalf("list error: %s", res.Error)
	}
	m := map[string]Branch{}
	for _, b := range res.Branches {
		m[b.Name] = b
	}
	return m
}

func TestListBasesAndStages(t *testing.T) {
	r := newRepo(t)
	baseSHA := r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "-b", "pre")
	preTip := r.commit("pre work")
	// dep is cut from the unmerged pre.
	r.git("checkout", "-q", "-b", "dep")
	r.commit("dep work")
	r.git("checkout", "-q", "main")
	r.git("branch", "fresh")
	r.feature("other")
	r.git("merge", "-q", "--no-ff", "-m", "merge other", "other")

	got := listed(t, r)
	if _, ok := got["main"]; ok {
		t.Fatal("main must not be listed")
	}
	if b := got["pre"]; b.Base == nil || b.Base.Branch != "main" || b.Base.Commit != baseSHA || b.Merge.Stage != model.BranchStageBranch {
		t.Fatalf("pre = %+v base=%+v", b, b.Base)
	}
	if b := got["dep"]; b.Base == nil || b.Base.Branch != "pre" || b.Base.Commit != preTip {
		t.Fatalf("dep base = %+v", b.Base)
	}
	if b := got["fresh"]; b.Base == nil || b.Base.Branch != "main" {
		t.Fatalf("fresh base = %+v", b.Base)
	}
	if b := got["other"]; b.Merge.Stage != model.BranchStageMerged || b.Subject != "other work" {
		t.Fatalf("other = %+v", b)
	}
}

func TestListBaseIsMergedPrerequisiteOnlyAtItsTip(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "-q", "-b", "pre")
	preTip := r.commit("pre work")
	r.git("checkout", "-q", "-b", "dep")
	r.commit("dep work")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "merge pre", "pre")
	// late is cut from main after pre was merged.
	r.git("checkout", "-q", "-b", "late")
	r.commit("late work")
	r.git("checkout", "-q", "main")

	got := listed(t, r)
	if b := got["dep"]; b.Base == nil || b.Base.Branch != "pre" || b.Base.Commit != preTip {
		t.Fatalf("dep base = %+v", b.Base)
	}
	if b := got["late"]; b.Base == nil || b.Base.Branch != "main" {
		t.Fatalf("late base = %+v", b.Base)
	}
}

func TestListWorktreeAndBase(t *testing.T) {
	r := newRepo(t)
	r.feature("feat")
	wt := filepath.Join(t.TempDir(), "wt")
	r.git("worktree", "add", "-q", wt, "feat")
	// macOS resolves /var to /private/var, so compare the resolved paths.
	want, _ := filepath.EvalSymlinks(wt)
	got := listed(t, r)["feat"].Worktree
	if have, _ := filepath.EvalSymlinks(got); have != want {
		t.Fatalf("worktree = %q, want %q", got, want)
	}
	if b := (Git{}).Base(context.Background(), r.dir, "feat"); b == nil || b.Branch != "main" {
		t.Fatalf("Base = %+v", b)
	}
	if b := (Git{}).Base(context.Background(), r.dir, "missing"); b != nil {
		t.Fatalf("missing branch Base = %+v", b)
	}
}

func TestListWithoutRepoPath(t *testing.T) {
	if res := (Git{}).List(context.Background(), "", ListPage{Limit: 10}); res.Error == "" {
		t.Fatal("want an error note")
	}
}

func TestListPages(t *testing.T) {
	r := newRepo(t)
	// Same commit time for all, so the name order decides.
	for _, n := range []string{"b", "a", "c", "d", "e"} {
		r.feature(n)
	}
	var names []string
	var after *Position
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		res := Git{}.List(context.Background(), r.dir, ListPage{After: after, Limit: 2})
		if res.Error != "" {
			t.Fatalf("list error: %s", res.Error)
		}
		if !res.Names["main"] || !res.Names["e"] {
			t.Fatalf("names = %v", res.Names)
		}
		for _, b := range res.Branches {
			names = append(names, b.Name)
		}
		if !res.More {
			if want := pages == 2; !want {
				t.Fatalf("last page at %d", pages)
			}
			break
		}
		last := res.Branches[len(res.Branches)-1]
		after = &Position{At: last.CommittedAt, Name: last.Name}
	}
	if len(names) != 5 {
		t.Fatalf("names = %v", names)
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Fatalf("duplicate %s in %v", n, names)
		}
		seen[n] = true
	}
	// Limit 0 judges nothing but still names every branch.
	res := Git{}.List(context.Background(), r.dir, ListPage{})
	if len(res.Branches) != 0 || res.More || len(res.Names) != 6 {
		t.Fatalf("names only = %+v", res)
	}
}

func TestMainBranchMaster(t *testing.T) {
	r := newRepo(t)
	r.git("branch", "-m", "master")
	r.git("checkout", "-q", "-b", "feat")
	tip := r.commit("feat work")
	r.git("checkout", "-q", "master")
	r.git("merge", "-q", "--no-ff", "-m", "merge feat", "feat")
	main, err := Git{}.MainBranch(context.Background(), r.dir)
	if err != nil || main != "master" {
		t.Fatalf("MainBranch = %q, %v", main, err)
	}
	got := r.eval("feat", "")
	if got.Stage != model.BranchStageMerged || got.Error != "" || got.Tip != tip {
		t.Errorf("merge into master = %+v", got)
	}
	b := listed(t, r)
	if _, ok := b["master"]; ok {
		t.Error("master listed as a feature branch")
	}
	if base := (Git{}).Base(context.Background(), r.dir, "feat"); base == nil || base.Branch != "master" {
		t.Errorf("base = %+v, want master", base)
	}
}

func TestMainBranchDetection(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	if m, err := (Git{}).MainBranch(ctx, r.dir); err != nil || m != "main" {
		t.Errorf("only main: %q, %v", m, err)
	}
	r.git("branch", "master")
	if _, err := (Git{}).MainBranch(ctx, r.dir); err == nil {
		t.Error("both main and master without origin/HEAD was accepted")
	}
	r.git("remote", "add", "origin", r.dir)
	r.git("update-ref", "refs/remotes/origin/master", "master")
	r.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	if m, err := (Git{}).MainBranch(ctx, r.dir); err != nil || m != "master" {
		t.Errorf("origin/HEAD: %q, %v", m, err)
	}
	r2 := newRepo(t)
	r2.git("branch", "-m", "trunk")
	if _, err := (Git{}).MainBranch(ctx, r2.dir); err == nil {
		t.Error("repository without main or master was accepted")
	}
}

func TestEvaluateManyMatchesEvaluate(t *testing.T) {
	r := newRepo(t)
	r.feature("open")
	r.feature("done")
	r.git("merge", "-q", "--no-ff", "--no-edit", "done")
	items := []EvalItem{{Branch: "open"}, {Branch: "done"}, {Branch: "nope"}}
	got := Git{}.EvaluateMany(context.Background(), r.dir, items)
	if len(got) != len(items) {
		t.Fatalf("got %d results", len(got))
	}
	for i, it := range items {
		if want := r.eval(it.Branch, it.HeadSHA); got[i] != want {
			t.Errorf("%s: got %+v, want %+v", it.Branch, got[i], want)
		}
	}
	if got[1].Stage != model.BranchStageMerged {
		t.Errorf("done: got %+v", got[1])
	}
}

// The cache is keyed by the commits a judgement depends on, so a branch that
// is merged after an earlier look must not keep its old answer.
func TestEvaluateNotStaleAfterMergeOrPush(t *testing.T) {
	r := newRepo(t)
	r.feature("feat")
	if got := r.eval("feat", ""); got.Stage != model.BranchStageBranch {
		t.Fatalf("before merge: %+v", got)
	}
	r.git("merge", "-q", "--no-ff", "--no-edit", "feat")
	if got := r.eval("feat", ""); got.Stage != model.BranchStageMerged {
		t.Fatalf("after merge: %+v", got)
	}
	// Publishing main moves origin/main, which must show as pushed.
	r.git("update-ref", "refs/remotes/origin/main", "refs/heads/main")
	if got := r.eval("feat", ""); got.Stage != model.BranchStagePushed {
		t.Fatalf("after push: %+v", got)
	}
}
