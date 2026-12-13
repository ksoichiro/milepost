package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// checkRepo is a repository with a branch feat that adds feat.txt.
func checkRepo(t *testing.T) (repo, tip string) {
	t.Helper()
	gitEnv(t)
	repo = newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "feat.txt")
	gitIn(t, repo, "checkout", "-q", "main")
	return repo, strings.TrimSpace(gitIn(t, repo, "rev-parse", "feat"))
}

// assertNoCheckWorktree fails when a check left a worktree or a directory.
func assertNoCheckWorktree(t *testing.T, repo, dir string) {
	t.Helper()
	if out := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
		t.Errorf("worktrees left:\n%s", out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Errorf("check directory not empty: %v", entries)
	}
}

func TestMergeCheckRunsCommandOnMergeResult(t *testing.T) {
	t.Parallel()
	repo, tip := checkRepo(t)
	// main moves on after the branch was cut: the check must see both sides.
	commitFile(t, repo, "main.txt")
	dir := filepath.Join(t.TempDir(), "checks")
	c := agent.MergeCheck{Dir: dir}

	res, err := c.Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "feat",
		Command: "test -f feat.txt && test -f main.txt && echo checked && git rev-list --merges --count HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA != tip || res.Outcome != model.CheckPassed || res.ExitCode != 0 || res.Command == "" {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.LogTail, "checked\n1\n") {
		t.Errorf("log tail = %q, want the command's output and a merge commit", res.LogTail)
	}
	if res.FinishedAt.IsZero() {
		t.Error("finished_at not set")
	}
	assertNoCheckWorktree(t, repo, dir)
	// The main checkout is not touched.
	if out := gitIn(t, repo, "status", "--porcelain"); out != "" {
		t.Errorf("main checkout changed: %q", out)
	}
	if n := strings.TrimSpace(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); n != "0" {
		t.Errorf("main got %s merge commits", n)
	}
}

func TestMergeCheckCommandFails(t *testing.T) {
	t.Parallel()
	repo, tip := checkRepo(t)
	dir := t.TempDir()
	res, err := agent.MergeCheck{Dir: dir}.Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "feat", Command: "echo broken; exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA != tip || res.Outcome != model.CheckFailed || res.ExitCode != 3 || !strings.Contains(res.LogTail, "broken") {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.Reason, "3") {
		t.Errorf("reason = %q, want the exit status", res.Reason)
	}
	assertNoCheckWorktree(t, repo, dir)
}

func TestMergeCheckMergeConflictFails(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "commit", "-q", "-am", "feat change")
	gitIn(t, repo, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "commit", "-q", "-am", "main change")
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")

	res, err := agent.MergeCheck{Dir: dir}.Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "feat", Command: "touch " + marker})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != model.CheckFailed || res.ExitCode != -1 || res.Command != "" || !strings.Contains(res.Reason, "Merge") {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.LogTail, "CONFLICT") {
		t.Errorf("log tail = %q, want git's conflict message", res.LogTail)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("the command ran after a failed merge")
	}
	assertNoCheckWorktree(t, repo, dir)
}

func TestMergeCheckTimesOut(t *testing.T) {
	t.Parallel()
	repo, _ := checkRepo(t)
	dir := t.TempDir()
	start := time.Now()
	// The background sleep holds the output pipe: the whole process group must go.
	res, err := agent.MergeCheck{Dir: dir, Timeout: 300 * time.Millisecond}.Run(t.Context(),
		agent.CheckInput{Repo: repo, Branch: "feat", Command: "sleep 30 & sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != model.CheckFailed || res.ExitCode != -1 || !strings.Contains(res.Reason, "Timed out") {
		t.Fatalf("result = %+v", res)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("took %v, the timeout did not stop the command", d)
	}
	assertNoCheckWorktree(t, repo, dir)
}

func TestMergeCheckSkipsDocumentationOnly(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	commitFile(t, repo, "docs/guide.md")
	commitFile(t, repo, "README.md")
	gitIn(t, repo, "checkout", "-q", "main")
	tip := strings.TrimSpace(gitIn(t, repo, "rev-parse", "feat"))
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")

	for _, command := range []string{"touch " + marker, ""} {
		res, err := agent.MergeCheck{Dir: dir}.Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "feat", Command: command})
		if err != nil {
			t.Fatal(err)
		}
		if res.SHA != tip || res.Outcome != model.CheckSkipped || res.Command != "" || res.Reason == "" {
			t.Fatalf("command %q: result = %+v", command, res)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("the command ran for a documentation-only change")
		}
	}
	assertNoCheckWorktree(t, repo, dir)
}

func TestMergeCheckWithoutCommandFails(t *testing.T) {
	t.Parallel()
	repo, tip := checkRepo(t)
	res, err := agent.MergeCheck{Dir: t.TempDir()}.Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "feat", Command: "  "})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA != tip || res.Outcome != model.CheckFailed || res.ExitCode != -1 || res.Reason == "" {
		t.Fatalf("result = %+v", res)
	}
}

func TestMergeCheckKeepsLogTail(t *testing.T) {
	t.Parallel()
	repo, _ := checkRepo(t)
	res, err := agent.MergeCheck{Dir: t.TempDir()}.Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "feat",
		Command: "i=0; while [ $i -lt 2000 ]; do echo line-$i; i=$((i+1)); done"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.LogTail) > agent.CheckLogTailBytes || !strings.HasSuffix(res.LogTail, "line-1999\n") || strings.Contains(res.LogTail, "line-0\n") {
		t.Errorf("log tail (%d bytes) = ...%q", len(res.LogTail), res.LogTail[max(0, len(res.LogTail)-40):])
	}
}

func TestMergeCheckUnknownBranch(t *testing.T) {
	t.Parallel()
	repo, _ := checkRepo(t)
	if _, err := (agent.MergeCheck{Dir: t.TempDir()}).Run(t.Context(), agent.CheckInput{Repo: repo, Branch: "nope", Command: "true"}); err == nil {
		t.Error("checked a branch that does not exist")
	}
}

func TestMergeCheckRemoteBranch(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	origin := newGitRepo(t)
	gitIn(t, origin, "checkout", "-q", "-b", "pr")
	commitFile(t, origin, "pr.txt")
	gitIn(t, origin, "checkout", "-q", "main")
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, filepath.Dir(clone), "clone", "-q", origin, clone)
	// Pushed after the clone: only a fetch brings it.
	gitIn(t, origin, "checkout", "-q", "pr")
	commitFile(t, origin, "later.txt")
	gitIn(t, origin, "checkout", "-q", "main")
	tip := strings.TrimSpace(gitIn(t, origin, "rev-parse", "pr"))

	res, err := agent.MergeCheck{Dir: t.TempDir()}.Run(t.Context(), agent.CheckInput{Repo: clone, Branch: "pr", Remote: true,
		Command: "test -f later.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA != tip || res.Outcome != model.CheckPassed {
		t.Fatalf("result = %+v, want a pass for %s", res, tip)
	}
}

// checkEnv is a local-merge project whose session branch is a real branch of
// a git repository.
func checkEnv(t *testing.T, command string, timeout time.Duration) (*finishEnv, string) {
	t.Helper()
	e, _ := newLocalEnv(t)
	repo, _ := checkRepo(t)
	gitIn(t, repo, "branch", e.a.Branch, "feat")
	tip := strings.TrimSpace(gitIn(t, repo, "rev-parse", "feat"))
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{RepoPath: &repo,
		AutoMergeCheckCommand: &command}); err != nil {
		t.Fatal(err)
	}
	setAutoMerge(t, e, model.AutoMergeDocsTests)
	e.m.SetMergeCheck(agent.MergeCheck{Dir: t.TempDir(), Timeout: timeout})
	return e, tip
}

func TestRunAutoMergeCheckStoresResult(t *testing.T) {
	e, tip := checkEnv(t, "exit 4", 0)
	res, err := e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != model.CheckFailed || res.ExitCode != 4 {
		t.Fatalf("result = %+v", res)
	}
	d, err := e.st.GetTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range d.Branches {
		if b.Branch != e.a.Branch {
			continue
		}
		if b.Check == nil || b.Check.SHA != tip || b.Check.ExitCode != 4 || b.Check.Command != "exit 4" {
			t.Fatalf("stored check = %+v", b.Check)
		}
		return
	}
	t.Fatalf("branch %s not on the task", e.a.Branch)
}

func TestRunAutoMergeCheckRefuses(t *testing.T) {
	e, _ := checkEnv(t, "true", 0)
	if _, err := e.m.RunAutoMergeCheck(t.Context(), e.id, "not-recorded"); !errors.Is(err, store.ErrNotFound) {
		t.Error("checked a branch that is not recorded on the task")
	}
	setAutoMerge(t, e, model.AutoMergeOff)
	if _, err := e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch); err == nil || !strings.Contains(err.Error(), "auto-merge") {
		t.Errorf("err = %v, want a refusal while auto-merge is off", err)
	}
}

func TestRunAutoMergeCheckOnePerProject(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "running")
	// The command fails when another check of the project is running.
	e, _ := checkEnv(t, "mkdir "+marker+" && sleep 0.3 && rmdir "+marker, 0)
	var wg sync.WaitGroup
	results := make([]model.BranchCheck, 3)
	errs := make([]error, 3)
	for i := range results {
		wg.Go(func() { results[i], errs[i] = e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch) })
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil || results[i].Outcome != model.CheckPassed {
			t.Errorf("run %d: %+v, %v (checks of one project overlapped)", i, results[i], errs[i])
		}
	}
}

func TestRunAutoMergeCheckCanceledWhileWaiting(t *testing.T) {
	e, _ := checkEnv(t, "sleep 1", 0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch)
	}()
	time.Sleep(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.m.RunAutoMergeCheck(ctx, e.id, e.a.Branch); err == nil {
		t.Error("a canceled wait still ran the check")
	}
	<-done
}
