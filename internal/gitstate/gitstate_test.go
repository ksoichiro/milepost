package gitstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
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
