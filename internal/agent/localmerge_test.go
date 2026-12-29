package agent_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/gitenv/gitenvtest"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// gitIn runs git in dir with the user's configuration isolated.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func commitFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "add "+name)
}

// fakeLocalGit reports the reasons it was given and records merges.
type fakeLocalGit struct {
	mu       sync.Mutex
	reasons  map[string]string
	mergeErr map[string]error
	merged   []string
	// files are the changed files ChangedFiles reports per branch.
	files map[string][]string
	// filesErr makes ChangedFiles of a branch fail.
	filesErr map[string]error
	// sizes are what DiffSize reports per branch.
	sizes map[string]model.DiffSize
	// tips are the tips MergeTip was asked to merge at, in order.
	tips []string
}

func (f *fakeLocalGit) MergeTip(ctx context.Context, repo, branch, tip string) error {
	f.mu.Lock()
	f.tips = append(f.tips, tip)
	f.mu.Unlock()
	return f.Merge(ctx, repo, branch)
}

func (f *fakeLocalGit) ChangedFiles(_ context.Context, _, branch string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.filesErr[branch]; err != nil {
		return nil, err
	}
	return f.files[branch], nil
}

func (f *fakeLocalGit) DiffSize(_ context.Context, _, branch string) (model.DiffSize, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sizes[branch], nil
}

func (f *fakeLocalGit) Reason(_ context.Context, _, branch string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reasons[branch], nil
}

func (f *fakeLocalGit) Merge(_ context.Context, _, branch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.mergeErr[branch]; err != nil {
		return err
	}
	f.merged = append(f.merged, branch)
	return nil
}

func newLocalEnv(t *testing.T) (*finishEnv, *fakeLocalGit) {
	t.Helper()
	lg := &fakeLocalGit{reasons: map[string]string{}, mergeErr: map[string]error{}}
	gh := &fakeGitHub{status: map[string]agent.PRStatus{}, viewErr: map[string]error{}, mergeErr: map[string]error{}, heads: map[string]string{}}
	e := newStartEnv(t, 10_000_000_000, func(c *agent.ManagerConfig) { c.GitHub = gh; c.LocalGit = lg }, hostSpawner(t))
	a := startStopped(t, e)
	b, err := startTask(t, e, agent.StartInput{Prompt: "second"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, b.ID) == model.AgentIdle })
	e.m.Stop(b.ID)
	waitFor(t, "stopped", func() bool { return e.state(t, b.ID) == model.AgentStopped })
	id, _ := model.ParseDisplayID("MOD-1")
	fe := &finishEnv{startEnv: e, gh: gh, a: a, b: b, id: id}
	mode := model.IntegrationLocalMerge
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Integration: &mode}); err != nil {
		t.Fatal(err)
	}
	return fe, lg
}

func branchURL(s *model.AgentSession) string { return agent.BranchURLPrefix + s.Branch }

func TestLocalMergeCandidatesAreSessionBranches(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.reasons[e.b.Branch] = agent.ReasonDirtyMain
	// A PR and a branch of no session are ignored in this mode.
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	if _, err := e.st.RecordBranch(t.Context(), "tester", e.id, model.RecordBranchInput{Branch: "elsewhere"}); err != nil {
		t.Fatal(err)
	}

	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{branchURL(e.a), branchURL(e.b)}; !slices.Equal(urls(got), want) {
		t.Fatalf("candidates = %v, want %v", urls(got), want)
	}
	if c := got[0]; !c.Mergeable || c.Reason != "" || c.Number != 0 || c.Title != e.a.Branch || c.State != "OPEN" {
		t.Errorf("first = %+v", c)
	}
	if c := got[1]; c.Mergeable || c.Reason != agent.ReasonDirtyMain {
		t.Errorf("second = %+v", c)
	}
}

func TestLocalMergeFinishMergesBranchesAndCleansUp(t *testing.T) {
	e, lg := newLocalEnv(t)
	res, err := e.m.Finish(t.Context(), "tester", e.id, []string{branchURL(e.a), branchURL(e.b)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{e.a.Branch, e.b.Branch}; !slices.Equal(lg.merged, want) {
		t.Errorf("merged = %v, want %v", lg.merged, want)
	}
	if want := []string{branchURL(e.a), branchURL(e.b)}; !slices.Equal(res.Merged, want) {
		t.Errorf("result merged = %v", res.Merged)
	}
	if len(e.gh.merged) != 0 {
		t.Errorf("gh merged %v", e.gh.merged)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if got := e.state(t, s.ID); got != model.AgentFinished {
			t.Errorf("state = %s", got)
		}
	}
}

func TestLocalMergeOnlyKeepsSessions(t *testing.T) {
	e, lg := newLocalEnv(t)
	res, err := e.m.Merge(t.Context(), "tester", e.id, []string{branchURL(e.a)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lg.merged, []string{e.a.Branch}) || !slices.Equal(res.Merged, []string{branchURL(e.a)}) {
		t.Errorf("merged = %v, result %v", lg.merged, res.Merged)
	}
	if got := e.state(t, e.a.ID); got == model.AgentFinished {
		t.Error("merge-only finished the session")
	}
}

func TestLocalMergeRejectsOpenBranchLeftBehind(t *testing.T) {
	e, lg := newLocalEnv(t)
	_, err := e.m.Finish(t.Context(), "tester", e.id, []string{branchURL(e.a)}, "")
	if err == nil || !strings.Contains(err.Error(), branchURL(e.b)) {
		t.Fatalf("err = %v, want one naming %s", err, branchURL(e.b))
	}
	if len(lg.merged) != 0 {
		t.Errorf("merged %v before the check failed", lg.merged)
	}
}

func TestLocalMergeRejectsUnmergeableAndPRs(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.reasons[e.a.Branch] = agent.ReasonNotOnMain
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	for _, u := range []string{branchURL(e.a), prURLOf(1), agent.BranchURLPrefix + "nope"} {
		if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{u}, ""); err == nil {
			t.Errorf("merge %s: no error", u)
		}
	}
	if len(lg.merged) != 0 || len(e.gh.merged) != 0 {
		t.Errorf("merged %v %v", lg.merged, e.gh.merged)
	}
}

func TestLocalMergeFailureIsMergeFailed(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.mergeErr[e.b.Branch] = errors.New("conflict")
	_, err := e.m.Finish(t.Context(), "tester", e.id, []string{branchURL(e.a), branchURL(e.b)}, "")
	var fe *agent.FinishError
	if !errors.Is(err, agent.ErrMergeFailed) || !errors.As(err, &fe) || !slices.Equal(fe.Merged, []string{branchURL(e.a)}) {
		t.Fatalf("err = %v", err)
	}
	if got := e.state(t, e.a.ID); got == model.AgentFinished {
		t.Error("session finished after a failed merge")
	}
}

func TestLocalMergeRetryCountsMergedBranch(t *testing.T) {
	e, lg := newLocalEnv(t)
	// Merge a's branch for real, as an earlier partial run did.
	commitFile(t, e.a.WorktreePath, "a-work.txt")
	gitIn(t, e.repo, "-c", "commit.gpgsign=false", "merge", "--no-ff", "--no-edit", e.a.Branch)

	res, err := e.m.Finish(t.Context(), "tester", e.id, []string{branchURL(e.a), branchURL(e.b)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lg.merged, []string{e.b.Branch}) {
		t.Errorf("merged now = %v, want only %s", lg.merged, e.b.Branch)
	}
	if !slices.Equal(res.Merged, []string{branchURL(e.a), branchURL(e.b)}) {
		t.Errorf("result merged = %v", res.Merged)
	}
	// a's branch is merged for real, so it goes with its worktree.
	if strings.Contains(e.branches(t), e.a.Branch+"\n") {
		t.Error("merged branch was kept")
	}
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	commitFile(t, dir, "base.txt")
	return dir
}

func TestGitMergerMerges(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "feat.txt")
	gitIn(t, repo, "checkout", "-q", "main")

	var g agent.GitMerger
	if r, err := g.Reason(t.Context(), repo, "feat"); err != nil || r != "" {
		t.Fatalf("reason = %q, %v", r, err)
	}
	if err := g.Merge(t.Context(), repo, "feat"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Fields(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); n[0] != "1" {
		t.Errorf("merge commits = %v, want a --no-ff merge", n)
	}
}

func TestGitMergerReasons(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	gitIn(t, repo, "branch", "feat")
	var g agent.GitMerger

	if r, _ := g.Reason(t.Context(), repo, "nope"); r != agent.ReasonNoBranch {
		t.Errorf("missing branch: %q", r)
	}
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, _ := g.Reason(t.Context(), repo, "feat"); r != agent.ReasonDirtyMain {
		t.Errorf("dirty: %q", r)
	}
	if err := g.Merge(t.Context(), repo, "feat"); err == nil {
		t.Error("merged into a dirty checkout")
	}
	if err := os.Remove(filepath.Join(repo, "dirty.txt")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "checkout", "-q", "feat")
	if r, _ := g.Reason(t.Context(), repo, "feat"); r != agent.ReasonNotOnMain {
		t.Errorf("not on main: %q", r)
	}
	if err := g.Merge(t.Context(), repo, "feat"); err == nil {
		t.Error("merged while not on main")
	}
}

func TestGitMergerAbortsOnConflict(t *testing.T) {
	t.Parallel()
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

	var g agent.GitMerger
	if err := g.Merge(t.Context(), repo, "feat"); err == nil {
		t.Fatal("conflicting merge succeeded")
	}
	if out := gitIn(t, repo, "status", "--porcelain"); out != "" {
		t.Errorf("checkout left dirty: %q", out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "MERGE_HEAD")); !os.IsNotExist(err) {
		t.Errorf("merge not aborted: %v", err)
	}
}

func gitEnv(t *testing.T) {
	t.Helper()
}

func TestGitMergerSerializesConcurrentMerges(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	repo := newGitRepo(t)
	names := []string{"f1", "f2", "f3", "f4"}
	for _, n := range names {
		gitIn(t, repo, "checkout", "-q", "-b", n, "main")
		commitFile(t, repo, n+".txt")
	}
	gitIn(t, repo, "checkout", "-q", "main")

	var g agent.GitMerger
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = g.Merge(t.Context(), repo, n)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("merge %s: %v", names[i], err)
		}
	}
	if n := strings.Fields(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); n[0] != "4" {
		t.Errorf("merge commits = %v, want 4", n)
	}
	if out := gitIn(t, repo, "status", "--porcelain"); out != "" {
		t.Errorf("checkout left dirty: %q", out)
	}
}

func TestGitMergerRefusesWhileMergeInProgress(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "commit", "-q", "-am", "feat change")
	gitIn(t, repo, "branch", "other")
	gitIn(t, repo, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "commit", "-q", "-am", "main change")
	// Leave a conflicted merge in progress, as someone working by hand would.
	cmd := exec.Command("git", "-C", repo, "merge", "--no-edit", "feat")
	_ = cmd.Run()
	if _, err := os.Stat(filepath.Join(repo, ".git", "MERGE_HEAD")); err != nil {
		t.Fatalf("setup: no merge in progress: %v", err)
	}

	var g agent.GitMerger
	r, err := g.Reason(t.Context(), repo, "other")
	if err != nil {
		t.Fatal(err)
	}
	if r != agent.ReasonMergeInProgress {
		t.Errorf("reason = %q", r)
	}
	if err := g.Merge(t.Context(), repo, "other"); err == nil {
		t.Error("merged while a merge was in progress")
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "MERGE_HEAD")); err != nil {
		t.Errorf("the merge in progress was aborted: %v", err)
	}
}

func TestLocalMergeCandidateListsInstructionFiles(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.files = map[string][]string{e.a.Branch: {"internal/x.go", "CLAUDE.md", "plugins/fuda/skills/s/SKILL.md"}, e.b.Branch: {"internal/y.go"}}
	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"CLAUDE.md", "plugins/fuda/skills/s/SKILL.md"}; !slices.Equal(got[0].InstructionFiles, want) || !got[0].Mergeable {
		t.Errorf("first = %+v, want mergeable with %v", got[0], want)
	}
	if got[1].InstructionFiles == nil || len(got[1].InstructionFiles) != 0 {
		t.Errorf("second InstructionFiles = %#v, want empty and not nil", got[1].InstructionFiles)
	}
}

func TestLocalMergeNeedsConfirmationForInstructionFiles(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.files = map[string][]string{e.a.Branch: {"AGENTS.md"}}
	_, err := e.m.Merge(t.Context(), "tester", e.id, []string{branchURL(e.a)}, "")
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "AGENTS.md") {
		t.Fatalf("err = %v, want ErrInvalid naming AGENTS.md", err)
	}
	if len(lg.merged) != 0 {
		t.Fatalf("merged %v without confirmation", lg.merged)
	}
	// A candidate without instruction files needs no confirmation.
	if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{branchURL(e.b)}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{branchURL(e.a)}, "", agent.ConfirmInstructionChanges()); err != nil {
		t.Fatal(err)
	}
	if want := []string{e.b.Branch, e.a.Branch}; !slices.Equal(lg.merged, want) {
		t.Errorf("merged = %v, want %v", lg.merged, want)
	}
}

func TestLocalMergeUsesProjectInstructionPaths(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.files = map[string][]string{e.a.Branch: {"AGENTS.md", "docs/rules.md"}}
	paths := []string{"docs/**"}
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{InstructionPaths: &paths}); err != nil {
		t.Fatal(err)
	}
	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"docs/rules.md"}; !slices.Equal(got[0].InstructionFiles, want) {
		t.Errorf("InstructionFiles = %v, want %v", got[0].InstructionFiles, want)
	}
}

func TestGitMergerChangedFiles(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "feat.txt")
	commitFile(t, repo, "CLAUDE.md")
	gitIn(t, repo, "checkout", "-q", "main")
	// Work that reached main after the branch point must not show up.
	commitFile(t, repo, "later.txt")

	var g agent.GitMerger
	got, err := g.ChangedFiles(t.Context(), repo, "feat")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"CLAUDE.md", "feat.txt"}; !slices.Equal(got, want) {
		t.Errorf("ChangedFiles = %v, want %v", got, want)
	}
	if _, err := g.ChangedFiles(t.Context(), repo, "nope"); err == nil {
		t.Error("missing branch accepted")
	}
}

func TestGitMergerMergedFiles(t *testing.T) {
	gitEnv(t)
	repo := newGitRepo(t)
	gitIn(t, repo, "mv", "base.txt", "old.txt")
	gitIn(t, repo, "commit", "-q", "-m", "name")
	gitIn(t, repo, "checkout", "-q", "-b", "feature")
	gitIn(t, repo, "mv", "old.txt", "new.txt")
	gitIn(t, repo, "commit", "-q", "-m", "move")
	gitIn(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "other.txt")
	gitIn(t, repo, "merge", "-q", "--no-ff", "-m", "merge", "feature")
	merge := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))

	// A move counts as both paths, and what main got meanwhile does not count.
	got, err := agent.GitMerger{}.MergedFiles(t.Context(), repo, merge)
	if err != nil || !slices.Equal(got, []string{"new.txt", "old.txt"}) {
		t.Errorf("files = %v, %v", got, err)
	}
	if _, err := (agent.GitMerger{}).MergedFiles(t.Context(), repo, "0123456789012345678901234567890123456789"); err == nil {
		t.Error("no error for an unknown commit")
	}
}

func TestGitMergerMasterBranch(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	gitIn(t, repo, "branch", "-m", "master")
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "feat.txt")
	gitIn(t, repo, "checkout", "-q", "master")

	var g agent.GitMerger
	if r, err := g.Reason(t.Context(), repo, "feat"); err != nil || r != "" {
		t.Fatalf("reason = %q, %v", r, err)
	}
	files, err := g.ChangedFiles(t.Context(), repo, "feat")
	if err != nil || !slices.Equal(files, []string{"feat.txt"}) {
		t.Errorf("ChangedFiles = %v, %v", files, err)
	}
	if err := g.Merge(t.Context(), repo, "feat"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Fields(gitIn(t, repo, "rev-list", "--merges", "--count", "master")); n[0] != "1" {
		t.Errorf("merge commits = %v, want a --no-ff merge", n)
	}
	gitIn(t, repo, "checkout", "-q", "feat")
	if r, _ := g.Reason(t.Context(), repo, "feat"); r != "Main checkout is not on master" {
		t.Errorf("not on master: %q", r)
	}
}

func TestGitMergerDiffSize(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "a.txt")
	commitFile(t, repo, "b.txt")
	gitIn(t, repo, "checkout", "-q", "main")
	// Work that reached main after the branch point must not count.
	commitFile(t, repo, "later.txt")

	var g agent.GitMerger
	got, err := g.DiffSize(t.Context(), repo, "feat")
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 2 || got.Lines < 2 {
		t.Errorf("DiffSize = %+v, want 2 files and at least 2 lines", got)
	}
	if _, err := g.DiffSize(t.Context(), repo, "nope"); err == nil {
		t.Error("missing branch accepted")
	}
}

func TestGitMergerMergeTipRefusesMovedBranch(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "feat.txt")
	checked := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	commitFile(t, repo, "later.txt")
	gitIn(t, repo, "checkout", "-q", "main")

	var g agent.GitMerger
	if err := g.MergeTip(t.Context(), repo, "feat", checked); !errors.Is(err, agent.ErrTipMoved) {
		t.Fatalf("MergeTip at an old tip = %v, want ErrTipMoved", err)
	}
	if n := strings.TrimSpace(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); n != "0" {
		t.Fatalf("main got %s merge commits", n)
	}
	if err := g.MergeTip(t.Context(), repo, "nope", checked); err == nil || errors.Is(err, agent.ErrTipMoved) {
		t.Errorf("MergeTip of a missing branch = %v", err)
	}
	tip := strings.TrimSpace(gitIn(t, repo, "rev-parse", "feat"))
	if err := g.MergeTip(t.Context(), repo, "feat", tip); err != nil {
		t.Fatal(err)
	}
	if n := strings.TrimSpace(gitIn(t, repo, "rev-list", "--merges", "--count", "main")); n != "1" {
		t.Errorf("merge commits = %s, want 1", n)
	}
}

// signingRepo is newGitRepo with a feat branch to merge, and its config set to
// sign every commit with the fake gpg of gitenvtest.
func signingRepo(t *testing.T) string {
	t.Helper()
	repo := newGitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	commitFile(t, repo, "feat.txt")
	gitIn(t, repo, "checkout", "-q", "main")
	for _, kv := range gitenvtest.SigningConfig {
		gitIn(t, repo, "config", kv[0], kv[1])
	}
	return repo
}

// The merge commit is signed with a gpg that only the login shell's PATH
// finds, as under launchd.
func TestGitMergerSignsWithLoginPath(t *testing.T) {
	t.Parallel()
	var g agent.GitMerger
	if err := g.Merge(t.Context(), signingRepo(t), "feat"); err == nil {
		t.Fatal("merge without the login PATH succeeded; the fake gpg should be missing")
	}

	gitenvtest.UseLoginPath(t)
	repo := signingRepo(t)
	if err := g.Merge(t.Context(), repo, "feat"); err != nil {
		t.Fatal(err)
	}
	if c := gitIn(t, repo, "cat-file", "commit", "main"); !strings.Contains(c, "gpgsig ") {
		t.Errorf("merge commit is not signed:\n%s", c)
	}
}
