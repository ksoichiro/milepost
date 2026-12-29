package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/gitenv"
	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// BranchURLPrefix starts the URL of a finish candidate that is a recorded
// branch, not a pull request: "branch:<name>" (local-merge integration).
const BranchURLPrefix = "branch:"

// Reasons a branch cannot be merged locally (PRStatus.Reason).
const (
	ReasonDirtyMain = "Main checkout has uncommitted changes"
	ReasonNoBranch  = "Branch not found"
	// ReasonMergeInProgress: a merge is already under way in the checkout
	// (MERGE_HEAD exists), started by hand or by something else.
	ReasonMergeInProgress = "Main checkout has a merge in progress"
)

// ReasonNotOnMain is the reason when the main branch is "main". Other
// repositories name theirs, as in "Main checkout is not on master".
var ReasonNotOnMain = reasonNotOn("main")

func reasonNotOn(main string) string { return "Main checkout is not on " + main }

// localMergeTimeout bounds one git command; a signing prompt or a hook may
// take a while, but nothing should hang finishing forever.
const localMergeTimeout = 2 * time.Minute

// LocalGit is the part of git that merging a branch into the project's main
// checkout needs.
type LocalGit interface {
	// Reason returns why branch cannot be merged into the checkout at repo
	// now, or "" when it can.
	Reason(ctx context.Context, repo, branch string) (string, error)
	// Merge merges branch into main with a merge commit. It refuses what
	// Reason reports, and leaves the checkout as it was when the merge fails.
	Merge(ctx context.Context, repo, branch string) error
}

// BranchFiles is implemented by a LocalGit that can list the files a branch
// changes. One without it reports no instruction files.
type BranchFiles interface {
	// ChangedFiles returns the paths branch changes relative to the main branch, as
	// `git diff main...branch` shows them.
	ChangedFiles(ctx context.Context, repo, branch string) ([]string, error)
}

// GitMerger runs git. It never pushes. The merge commit is made by the git of
// the server process, so commit.gpgsign or a hook that needs a TTY or a
// passphrase prompt can keep it waiting until localMergeTimeout.
type GitMerger struct{}

// repoLocks serializes merges per checkout: two merges into one working tree
// would trip over each other's index and MERGE_HEAD.
var repoLocks sync.Map // cleaned repo path -> *sync.Mutex

func lockRepo(repo string) func() {
	v, _ := repoLocks.LoadOrStore(canonical(repo), &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (g GitMerger) mergeInProgress(ctx context.Context, repo string) (bool, error) {
	_, code, err := g.run(ctx, repo, "rev-parse", "-q", "--verify", "MERGE_HEAD")
	if err != nil {
		return false, err
	}
	return code == 0, nil
}

var _ LocalGit = GitMerger{}

// run returns the combined output; a non-zero exit is reported through code.
func (GitMerger) run(ctx context.Context, repo string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, localMergeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Env = append(gitenv.Environ(), "GIT_TERMINAL_PROMPT=0")
	err := cmd.Run()
	if err == nil {
		return out.String(), 0, nil
	}
	if ctx.Err() != nil {
		return out.String(), -1, fmt.Errorf("git %s timed out", args[0])
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), ee.ExitCode(), nil
	}
	return "", -1, fmt.Errorf("run git: %w", err)
}

func (g GitMerger) Reason(ctx context.Context, repo, branch string) (string, error) {
	main, err := gitstate.Git{}.MainBranch(ctx, repo)
	if err != nil {
		return err.Error(), nil
	}
	out, code, err := g.run(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return "", err
	}
	if code != 0 || strings.TrimSpace(out) != main {
		return reasonNotOn(main), nil
	}
	// Before the dirty check: an unfinished merge also leaves the tree dirty.
	if busy, err := g.mergeInProgress(ctx, repo); err != nil {
		return "", err
	} else if busy {
		return ReasonMergeInProgress, nil
	}
	out, code, err = g.run(ctx, repo, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("git status: %s", strings.TrimSpace(out))
	}
	if strings.TrimSpace(out) != "" {
		return ReasonDirtyMain, nil
	}
	_, code, err = g.run(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return ReasonNoBranch, nil
	}
	return "", nil
}

var _ BranchFiles = GitMerger{}

func (g GitMerger) ChangedFiles(ctx context.Context, repo, branch string) ([]string, error) {
	main, err := gitstate.Git{}.MainBranch(ctx, repo)
	if err != nil {
		return nil, err
	}
	return g.diffNames(ctx, repo, main+"...refs/heads/"+branch)
}

func (g GitMerger) diffNames(ctx context.Context, repo string, args ...string) ([]string, error) {
	args = append([]string{"diff", "--name-only", "-z"}, args...)
	out, code, err := g.run(ctx, repo, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("git diff: %s", strings.TrimSpace(out))
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// MergeFiles is implemented by a LocalGit that can list the files a merge
// brought into the main branch, which ChangedFiles cannot tell any more once
// the branch is merged.
type MergeFiles interface {
	// MergedFiles returns the paths that differ between the first parent of
	// the merge commit and the merge commit.
	MergedFiles(ctx context.Context, repo, commit string) ([]string, error)
}

var _ MergeFiles = GitMerger{}

func (g GitMerger) MergedFiles(ctx context.Context, repo, commit string) ([]string, error) {
	// A rename counts as both of its paths, so moving a file out of a place
	// that matters does not hide it.
	return g.diffNames(ctx, repo, "--no-renames", commit+"^1", commit)
}

// DiffSize measures the change of branch against the main branch from
// `git diff --numstat`. A pull request whose branch is not local gets its size
// from the pull request itself, not from here.
func (g GitMerger) DiffSize(ctx context.Context, repo, branch string) (model.DiffSize, error) {
	main, err := gitstate.Git{}.MainBranch(ctx, repo)
	if err != nil {
		return model.DiffSize{}, err
	}
	out, code, err := g.run(ctx, repo, "diff", "--numstat", main+"...refs/heads/"+branch)
	if err != nil {
		return model.DiffSize{}, err
	}
	if code != 0 {
		return model.DiffSize{}, fmt.Errorf("git diff: %s", strings.TrimSpace(out))
	}
	return model.ParseNumstat(out), nil
}

func (g GitMerger) Merge(ctx context.Context, repo, branch string) error {
	defer lockRepo(repo)()
	return g.mergeLocked(ctx, repo, branch)
}

// TipMerger is implemented by a LocalGit that can refuse a merge when the
// branch moved past a known commit. The auto-merge uses it so that what it
// merges is the tip its checks ran on.
type TipMerger interface {
	// MergeTip is Merge that first checks, inside the same lock, that branch
	// points at tip; ErrTipMoved when it does not.
	MergeTip(ctx context.Context, repo, branch, tip string) error
}

// ErrTipMoved means a branch or pull request moved past the commit its
// auto-merge checks ran on.
var ErrTipMoved = errors.New("the branch moved since its checks ran")

var _ TipMerger = GitMerger{}

func (g GitMerger) MergeTip(ctx context.Context, repo, branch, tip string) error {
	defer lockRepo(repo)()
	out, code, err := g.run(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("branch %s not found", branch)
	}
	if got := strings.TrimSpace(out); got != tip {
		return fmt.Errorf("%w: %s is at %s, checked %s", ErrTipMoved, branch, shortSHA(got), shortSHA(tip))
	}
	return g.mergeLocked(ctx, repo, branch)
}

func shortSHA(sha string) string { return sha[:min(len(sha), 12)] }

// mergeLocked is Merge for a caller that holds the repository lock.
func (g GitMerger) mergeLocked(ctx context.Context, repo, branch string) error {
	// Checked inside the lock: a merge that ran meanwhile changes the answer.
	reason, err := g.Reason(ctx, repo, branch)
	if err != nil {
		return err
	}
	if reason != "" {
		return errors.New(reason)
	}
	out, code, err := g.run(ctx, repo, "merge", "--no-ff", "--no-edit", "refs/heads/"+branch)
	if err == nil && code == 0 {
		return nil
	}
	// Abort only a merge this call started. Without MERGE_HEAD git failed
	// before merging, and aborting would be wrong or fail.
	bg := context.WithoutCancel(ctx)
	if busy, herr := g.mergeInProgress(bg, repo); herr == nil && busy {
		_, _, _ = g.run(bg, repo, "merge", "--abort")
	}
	if err != nil {
		if strings.Contains(err.Error(), "timed out") {
			return fmt.Errorf("%w (the server's git may be waiting for a GPG passphrase or a hook that needs a terminal)", err)
		}
		return err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return fmt.Errorf("git merge %s failed: %s", branch, lines[len(lines)-1])
}

func (m *Manager) localGit() LocalGit {
	if m.cfg.LocalGit == nil {
		return GitMerger{}
	}
	return m.cfg.LocalGit
}

// mergesLocally reports whether the project's integration is local-merge, and
// refuses one whose checkout cannot be used.
func (m *Manager) mergesLocally(pl *place, p *model.Project) (bool, error) {
	if p.Integration != model.IntegrationLocalMerge {
		return false, nil
	}
	if pl.repo == "" {
		if pl.remote() && pl.q.runner() == "" {
			return false, fmt.Errorf("%w: no runner of project %s can merge", store.ErrUnavailable, p.Prefix)
		}
		return false, fmt.Errorf("%w: project %s has no repo_path to merge in", store.ErrInvalid, p.Prefix)
	}
	return true, m.checkPlace(pl)
}

// Parts of the reason given while a prerequisite is not merged yet.
const (
	ReasonPrerequisitePrefix = "Merge "
	ReasonPrerequisiteSuffix = " first"
)

// unmergedPrerequisite returns the display ID of a prerequisite (a task that
// blocks d) that is not done or canceled and still has a branch that is not
// merged, or "". Merging in dependency order keeps main's history in order
// (design 2.6 of task dependencies). A prerequisite that cannot be read does
// not block, and neither does one in another project: its branch is in
// another repository.
func (m *Manager) unmergedPrerequisite(ctx context.Context, d *model.TaskDetail) string {
	for _, r := range d.Related {
		if r.Kind != "blocked_by" {
			continue
		}
		id, err := model.ParseDisplayID(r.DisplayID)
		if err != nil {
			continue
		}
		pd, err := m.st.GetTask(ctx, id)
		if err != nil || pd.ProjectID != d.ProjectID ||
			pd.StatusCategory == model.CategoryDone || pd.StatusCategory == model.CategoryCanceled {
			continue
		}
		for _, b := range pd.Branches {
			if b.Merge.Stage == model.BranchStageBranch {
				return r.DisplayID
			}
		}
	}
	return ""
}

func branchBelongs(b model.TaskBranch, a model.AgentSession) bool {
	return (b.AgentID != "" && b.AgentID == a.ID) || (a.Branch != "" && b.Branch == a.Branch)
}

func sessionBranch(d *model.TaskDetail, name string) (model.TaskBranch, bool) {
	for _, b := range d.Branches {
		if b.Branch == name && slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return branchBelongs(b, a) }) {
			return b, true
		}
	}
	return model.TaskBranch{}, false
}

func branchIsMerged(b model.TaskBranch) bool {
	return b.Merge.Stage == model.BranchStageMerged || b.Merge.Stage == model.BranchStagePushed
}

// branchCandidates lists the task's session branches that are not merged yet.
func (m *Manager) branchCandidates(ctx context.Context, d *model.TaskDetail, pl *place, autoMerge string, patterns []string) []PRStatus {
	out := []PRStatus{}
	first := m.unmergedPrerequisite(ctx, d)
	for _, b := range d.Branches {
		if _, ok := sessionBranch(d, b.Branch); !ok || b.Merge.Stage != model.BranchStageBranch {
			continue
		}
		s := PRStatus{URL: BranchURLPrefix + b.Branch, Title: b.Branch, State: "OPEN", InstructionFiles: []string{}}
		reason, err := pl.git.Reason(ctx, pl.repo, b.Branch)
		if err != nil {
			reason = "Could not check: " + err.Error()
		}
		mergeReason := reason
		if reason == "" && first != "" {
			reason = ReasonPrerequisitePrefix + first + ReasonPrerequisiteSuffix
		}
		lister, canList := pl.git.(BranchFiles)
		// The auto-merge gates need the files even of a candidate the owner
		// cannot merge now, to tell which gate stops it first.
		var files []string
		filesErr := errFilesUnknown
		if canList && (reason == "" || autoMergeOn(autoMerge)) {
			files, filesErr = lister.ChangedFiles(ctx, pl.repo, b.Branch)
		}
		if reason == "" && canList {
			if filesErr != nil {
				// Not knowing what the branch changes must not let it through.
				reason = "Could not check: " + filesErr.Error()
			}
			s.InstructionFiles = model.MatchInstructionPaths(patterns, files)
		}
		s.Reason, s.Mergeable = reason, reason == ""
		in := autoMergeInput{mode: autoMerge, files: files, filesErr: filesErr, patterns: patterns,
			prerequisite: first, mergeReason: mergeReason, check: checkFor(b, b.Merge.Tip),
			verdict: verdictFor(d, b.Merge.Tip)}
		if sizer, ok := pl.git.(BranchSize); ok {
			in.size = func() (model.DiffSize, error) { return sizer.DiffSize(ctx, pl.repo, b.Branch) }
		}
		s.AutoMerge = evaluateAutoMerge(in)
		out = append(out, s)
	}
	return out
}

// mergeBranch merges the candidate "branch:<name>" into the project's main
// checkout.
func (m *Manager) mergeBranch(ctx context.Context, d *model.TaskDetail, u string) error {
	pl, p, err := m.taskSource(ctx, d)
	if err != nil {
		return err
	}
	local, err := m.mergesLocally(pl, p)
	if err != nil {
		return err
	}
	if !local {
		return fmt.Errorf("project %s does not use local-merge integration", d.Prefix)
	}
	branch := strings.TrimPrefix(u, BranchURLPrefix)
	if tip, ok := expectedTip(ctx, u); ok {
		if tm, ok := pl.git.(TipMerger); ok {
			return tm.MergeTip(ctx, pl.repo, branch, tip)
		}
	}
	return pl.git.Merge(ctx, pl.repo, branch)
}

// mergePR merges a pull request with method, at the expected head when the
// auto-merge set one and the client can check it.
func (m *Manager) mergePR(ctx context.Context, d *model.TaskDetail, u, method string) error {
	pl, _, err := m.taskSource(ctx, d)
	if err != nil {
		return err
	}
	if head, ok := expectedTip(ctx, u); ok {
		if hm, ok := pl.github.(HeadMerger); ok {
			return hm.MergeHead(ctx, u, method, head)
		}
	}
	return pl.github.Merge(ctx, u, method)
}

type expectedTipsKey struct{}

// withExpectedTips makes the merges under ctx refuse a candidate (by its
// finish URL) whose tip is not the one given. It travels in ctx because the
// finish path between the auto-merge and the merge call is the owner's
// Merge and finish, which has no use for it.
func withExpectedTips(ctx context.Context, tips map[string]string) context.Context {
	return context.WithValue(ctx, expectedTipsKey{}, tips)
}

func expectedTip(ctx context.Context, u string) (string, bool) {
	tips, _ := ctx.Value(expectedTipsKey{}).(map[string]string)
	tip, ok := tips[u]
	return tip, ok && tip != ""
}
