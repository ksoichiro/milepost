package agent

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
)

// RemoteWorktrees are the worktrees on a runner's machine.
type RemoteWorktrees struct{ q *remoteCalls }

// RemoteGit merges in the checkout on a runner's machine.
type RemoteGit struct{ q *remoteCalls }

// RemoteGitHub asks GitHub with the gh of a runner of the project.
type RemoteGitHub struct{ q *remoteCalls }

// RemoteRepo reads the repository on a runner's machine.
type RemoteRepo struct{ q *remoteCalls }

// RemoteState evaluates branches of the repository on a runner's machine. An
// answer it cannot get is a note in the result, as with a broken repository.
type RemoteState struct{ q *remoteCalls }

// RemoteCheck runs the merge check on a runner's machine.
type RemoteCheck struct{ q *remoteCalls }

// RemoteHosts starts and stops the hosts of sessions on a runner's machine.
type RemoteHosts struct{ q *remoteCalls }

var (
	_ WorktreeRunner = RemoteWorktrees{}
	_ LocalGit       = RemoteGit{}
	_ BranchFiles    = RemoteGit{}
	_ BranchSize     = RemoteGit{}
	_ TipMerger      = RemoteGit{}
	_ MergeFiles     = RemoteGit{}
	_ GitHubClient   = RemoteGitHub{}
	_ HeadMerger     = RemoteGitHub{}
	_ PRFiles        = RemoteGitHub{}
	_ PRMergeCommit  = RemoteGitHub{}
	_ BranchChecker  = RemoteCheck{}

	_ runner.RepoReader = RemoteRepo{}

	_ gitstate.Evaluator       = RemoteState{}
	_ gitstate.BatchEvaluator  = RemoteState{}
	_ gitstate.Lister          = RemoteState{}
	_ gitstate.Grapher         = RemoteState{}
	_ gitstate.MergedLister    = RemoteState{}
	_ gitstate.MergedSHALister = RemoteState{}
	_ gitstate.MergeChecker    = RemoteState{}
	_ gitstate.MergeReader     = RemoteState{}
	_ gitstate.MergeDater      = RemoteState{}
)

var errOddAnswer = errors.New("the runner's answer does not match the question")

// ask makes a call that can be repeated as it is.
func ask[Out any](ctx context.Context, q *remoteCalls, kind string, in any) (Out, error) {
	return callRemote(ctx, q, remoteCall[Out]{kind: kind, in: in})
}

// Fetch implements WorktreeRunner. Like the local one it says nothing when
// origin cannot be reached. Without a path the runner is not known yet: the job
// that makes the worktree fetches.
func (r RemoteWorktrees) Fetch(ctx context.Context, repo string) {
	if repo == "" {
		return
	}
	if _, err := ask[none](ctx, r.q, model.RunnerJobGitFetch, gitInput{Repo: repo}); err != nil {
		slog.Warn("could not fetch on the runner", "err", err)
	}
}

func (r RemoteWorktrees) create(ctx context.Context, in worktreeInput) (worktreeOutput, error) {
	c := remoteCall[worktreeOutput]{kind: model.RunnerJobWorktreeCreate, in: in}
	if r.q.runner() == "" {
		c.tool = r.q.tool
	}
	return callRemote(ctx, r.q, c)
}

// EnsureInitialCommit implements WorktreeRunner.
func (r RemoteWorktrees) EnsureInitialCommit(ctx context.Context, repo, name, description string) (bool, error) {
	out, err := r.create(ctx, worktreeInput{Step: stepInitialCommit, Repo: repo, Name: name, Description: description})
	return out.Made, err
}

// Create implements WorktreeRunner.
func (r RemoteWorktrees) Create(ctx context.Context, repo, task string) (Worktree, error) {
	return r.CreateFrom(ctx, repo, task, Base{})
}

// CreateFrom implements WorktreeRunner.
func (r RemoteWorktrees) CreateFrom(ctx context.Context, repo, task string, from Base) (Worktree, error) {
	in := worktreeInput{Step: stepCreate, Repo: repo, Task: task, From: from}
	if w := workOf(ctx); w != nil {
		in.Owner = w.name
	}
	out, err := r.create(ctx, in)
	return out.Worktree, err
}

// Recreate implements WorktreeRunner.
func (r RemoteWorktrees) Recreate(ctx context.Context, repo, path, branch string) (Worktree, []string, error) {
	return r.again(ctx, worktreeInput{Step: stepRecreate, Repo: repo, Path: path, Branch: branch})
}

// Restore implements WorktreeRunner.
func (r RemoteWorktrees) Restore(ctx context.Context, repo, path, branch, baseCommit string) (Worktree, []string, error) {
	return r.again(ctx, worktreeInput{Step: stepRestore, Repo: repo, Path: path, Branch: branch, BaseCommit: baseCommit})
}

// again makes a worktree at a path that is known, so what a lost try made can
// be looked for there.
func (r RemoteWorktrees) again(ctx context.Context, in worktreeInput) (Worktree, []string, error) {
	out, err := callRemote(ctx, r.q, remoteCall[worktreeOutput]{
		kind: model.RunnerJobWorktreeCreate, in: in,
		confirm: func(ctx context.Context) (out worktreeOutput, done bool, err error) {
			list, err := r.ListLinked(ctx, in.Repo)
			if err != nil {
				return out, false, err
			}
			i := slices.IndexFunc(list, func(w Worktree) bool { return w.Path == in.Path })
			if i < 0 {
				return out, false, nil
			}
			out.Worktree = list[i]
			if out.Worktree.BaseCommit = in.BaseCommit; in.BaseCommit == "" {
				if out.Worktree.BaseCommit, err = r.BranchTip(ctx, in.Path, out.Worktree.Branch); err != nil {
					return out, false, err
				}
			}
			out.Warnings = []string{"The runner was lost while it made the worktree. Check that no file is missing."}
			return out, true, nil
		},
	})
	return out.Worktree, out.Warnings, err
}

// CopyLocalFiles implements WorktreeRunner.
func (r RemoteWorktrees) CopyLocalFiles(ctx context.Context, repo, worktree string, files []string) []string {
	if len(files) == 0 {
		return nil
	}
	out, err := r.create(ctx, worktreeInput{Step: stepCopyFiles, Repo: repo, Path: worktree, Files: files})
	if err != nil {
		return []string{"Could not copy the local files: " + err.Error()}
	}
	return out.Warnings
}

func (r RemoteWorktrees) remove(ctx context.Context, in worktreeInput) error {
	_, err := ask[none](ctx, r.q, model.RunnerJobWorktreeRemove, in)
	return err
}

// Remove implements WorktreeRunner.
func (r RemoteWorktrees) Remove(ctx context.Context, repo, path, branch string, deleteBranch bool) error {
	return r.remove(ctx, worktreeInput{Step: stepRemove, Repo: repo, Path: path, Branch: branch, Delete: deleteBranch})
}

// RemovePRMerged implements WorktreeRunner.
func (r RemoteWorktrees) RemovePRMerged(ctx context.Context, repo, path, branch, head string) error {
	return r.remove(ctx, worktreeInput{Step: stepPRMerged, Repo: repo, Path: path, Branch: branch, Into: head})
}

// RemoveMerged implements WorktreeRunner.
func (r RemoteWorktrees) RemoveMerged(ctx context.Context, repo, path, branch, into string) error {
	return r.remove(ctx, worktreeInput{Step: stepMerged, Repo: repo, Path: path, Branch: branch, Into: into})
}

// RemoveForce implements WorktreeRunner.
func (r RemoteWorktrees) RemoveForce(ctx context.Context, repo, path, branch string) error {
	return r.remove(ctx, worktreeInput{Step: stepForce, Repo: repo, Path: path, Branch: branch})
}

// RemoveEmpty implements WorktreeRunner. It fails for a directory that is not
// there, so what a lost try did is looked at before another one.
func (r RemoteWorktrees) RemoveEmpty(ctx context.Context, path string) error {
	_, err := callRemote(ctx, r.q, remoteCall[none]{
		kind: model.RunnerJobWorktreeRemove, in: worktreeInput{Step: stepEmpty, Path: path},
		confirm: func(ctx context.Context) (none, bool, error) {
			s, err := r.Check(ctx, path)
			return none{}, err == nil && !s.Dir, err
		},
	})
	return err
}

// CleanIgnored implements WorktreeRunner.
func (r RemoteWorktrees) CleanIgnored(ctx context.Context, path string, localFiles []string) (freed int64, found bool, err error) {
	out, err := ask[worktreeOutput](ctx, r.q, model.RunnerJobWorktreeClean, worktreeInput{Path: path, Files: localFiles})
	return out.Freed, out.Found, err
}

// Check implements WorktreeRunner.
func (r RemoteWorktrees) Check(ctx context.Context, path string) (WorktreeState, error) {
	return ask[WorktreeState](ctx, r.q, model.RunnerJobGitReadWorktree, gitInput{Path: path})
}

// BranchTip implements WorktreeRunner.
func (r RemoteWorktrees) BranchTip(ctx context.Context, path, branch string) (string, error) {
	return ask[string](ctx, r.q, model.RunnerJobGitReadTip, gitInput{Path: path, Branch: branch})
}

// Changes implements WorktreeRunner.
func (r RemoteWorktrees) Changes(ctx context.Context, path, base string) ([]Change, error) {
	return ask[[]Change](ctx, r.q, model.RunnerJobGitReadChanges, gitInput{Path: path, Base: base})
}

// FileDiff implements WorktreeRunner.
func (r RemoteWorktrees) FileDiff(ctx context.Context, path, base, rel string) (status, diff string, err error) {
	out, err := ask[fileDiff](ctx, r.q, model.RunnerJobGitReadFileDiff, gitInput{Path: path, Base: base, File: rel})
	return out.Status, out.Diff, err
}

// ReadFile implements WorktreeRunner.
func (r RemoteWorktrees) ReadFile(ctx context.Context, path, rel string) (FileContent, error) {
	return ask[FileContent](ctx, r.q, model.RunnerJobGitReadFile, gitInput{Path: path, File: rel})
}

// Files implements WorktreeRunner.
func (r RemoteWorktrees) Files(ctx context.Context, path string) (WorktreeFiles, error) {
	return ask[WorktreeFiles](ctx, r.q, model.RunnerJobGitReadTree, gitInput{Path: path})
}

// ListLinked implements WorktreeRunner.
func (r RemoteWorktrees) ListLinked(ctx context.Context, repo string) ([]Worktree, error) {
	return ask[[]Worktree](ctx, r.q, model.RunnerJobGitReadWorktrees, gitInput{Repo: repo})
}

func (r RemoteWorktrees) disk(ctx context.Context, in worktreeInput) (worktreeOutput, error) {
	return ask[worktreeOutput](ctx, r.q, model.RunnerJobDiskReport, in)
}

// ListUnderRoot implements WorktreeRunner.
func (r RemoteWorktrees) ListUnderRoot(ctx context.Context) ([]string, error) {
	out, err := r.disk(ctx, worktreeInput{Step: stepUnderRoot})
	return out.Paths, err
}

// ResolvePaths implements WorktreeRunner.
func (r RemoteWorktrees) ResolvePaths(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return []string{}, nil
	}
	out, err := r.disk(ctx, worktreeInput{Step: stepResolve, Paths: paths})
	if err == nil && len(out.Paths) != len(paths) {
		err = errOddAnswer
	}
	return out.Paths, err
}

// Measure implements WorktreeRunner.
func (r RemoteWorktrees) Measure(ctx context.Context, path string, worktree bool) (DiskUsage, error) {
	out, err := r.disk(ctx, worktreeInput{Step: stepMeasure, Path: path, IsWorktree: worktree})
	return out.Usage, err
}

// FreeSpace implements WorktreeRunner.
func (r RemoteWorktrees) FreeSpace(ctx context.Context) (free, total uint64) {
	out, err := r.disk(ctx, worktreeInput{Step: stepFreeSpace})
	if err != nil {
		return 0, 0
	}
	return out.Free, out.Total
}

// Reason implements LocalGit.
func (r RemoteGit) Reason(ctx context.Context, repo, branch string) (string, error) {
	return ask[string](ctx, r.q, model.RunnerJobGitReadReason, gitInput{Repo: repo, Branch: branch})
}

// ChangedFiles implements BranchFiles.
func (r RemoteGit) ChangedFiles(ctx context.Context, repo, branch string) ([]string, error) {
	return ask[[]string](ctx, r.q, model.RunnerJobGitReadFiles, gitInput{Repo: repo, Branch: branch})
}

// MergedFiles implements MergeFiles.
func (r RemoteGit) MergedFiles(ctx context.Context, repo, commit string) ([]string, error) {
	return ask[[]string](ctx, r.q, model.RunnerJobGitReadMergeFiles, stateInput{Repo: repo, Rev: commit})
}

// DiffSize implements BranchSize.
func (r RemoteGit) DiffSize(ctx context.Context, repo, branch string) (model.DiffSize, error) {
	return ask[model.DiffSize](ctx, r.q, model.RunnerJobGitReadDiffSize, gitInput{Repo: repo, Branch: branch})
}

// Merge implements LocalGit.
func (r RemoteGit) Merge(ctx context.Context, repo, branch string) error {
	return r.MergeTip(ctx, repo, branch, "")
}

// MergeTip implements TipMerger.
func (r RemoteGit) MergeTip(ctx context.Context, repo, branch, tip string) error {
	_, err := callRemote(ctx, r.q, remoteCall[none]{
		kind: model.RunnerJobGitMerge, in: gitInput{Repo: repo, Branch: branch, Tip: tip},
		confirm: func(ctx context.Context) (none, bool, error) {
			list, err := RemoteState(r).evaluate(ctx, repo, []gitstate.EvalItem{{Branch: branch, HeadSHA: tip}})
			if err != nil {
				return none{}, false, err
			}
			return none{}, list[0].Stage == model.BranchStageMerged || list[0].Stage == model.BranchStagePushed, nil
		},
	})
	return err
}

func gh[Out any](ctx context.Context, r RemoteGitHub, kind, url string) (Out, error) {
	return callRemote(ctx, r.q, remoteCall[Out]{kind: kind, in: ghInput{URL: url}, anywhere: true})
}

// View implements GitHub.
func (r RemoteGitHub) View(ctx context.Context, url string) (PRStatus, error) {
	out, err := gh[wirePR](ctx, r, model.RunnerJobGHReadView, url)
	return out.status(), err
}

// Check implements PRChecker.
func (r RemoteGitHub) Check(ctx context.Context, url string) (model.PRCheck, error) {
	return gh[model.PRCheck](ctx, r, model.RunnerJobGHReadCheck, url)
}

// Files implements PRFiles.
func (r RemoteGitHub) Files(ctx context.Context, url string) ([]string, error) {
	return gh[[]string](ctx, r, model.RunnerJobGHReadFiles, url)
}

// MergeCommit implements PRMergeCommit.
func (r RemoteGitHub) MergeCommit(ctx context.Context, url string) (string, error) {
	return gh[string](ctx, r, model.RunnerJobGHReadMergeCommit, url)
}

// Merge implements GitHub.
func (r RemoteGitHub) Merge(ctx context.Context, url, method string) error {
	return r.MergeHead(ctx, url, method, "")
}

// MergeHead implements HeadMerger.
func (r RemoteGitHub) MergeHead(ctx context.Context, url, method, head string) error {
	_, err := callRemote(ctx, r.q, remoteCall[none]{
		kind: model.RunnerJobGHMerge, in: ghInput{URL: url, Method: method, Head: head}, anywhere: true,
		confirm: func(ctx context.Context) (none, bool, error) {
			s, err := r.View(ctx, url)
			return none{}, err == nil && s.State == model.PRStateMerged, err
		},
	})
	return err
}

// Rerun implements PRRerunner.
func (r RemoteGitHub) Rerun(ctx context.Context, prURL string, runIDs []int64) error {
	in := &ghInput{URL: prURL, Runs: runIDs}
	_, err := callRemote(ctx, r.q, remoteCall[none]{
		kind: model.RunnerJobGHRerun, in: in, anywhere: true,
		confirm: func(ctx context.Context) (none, bool, error) {
			c, err := r.Check(ctx, prURL)
			if err != nil {
				return none{}, false, err
			}
			// A run that was started again no longer counts as failed, and
			// GitHub refuses to rerun one that is running.
			in.Runs = slices.DeleteFunc(slices.Clone(runIDs), func(id int64) bool { return !slices.Contains(c.FailedRuns, id) })
			return none{}, len(in.Runs) == 0, nil
		},
	})
	return err
}

// CheckDir implements runner.RepoReader.
func (r RemoteRepo) CheckDir(ctx context.Context, path string) error {
	_, err := ask[none](ctx, r.q, model.RunnerJobGitReadDir, gitInput{Path: path})
	return err
}

// MainBranch implements runner.RepoReader.
func (r RemoteRepo) MainBranch(ctx context.Context, repo string) (string, error) {
	return ask[string](ctx, r.q, model.RunnerJobGitReadMain, gitInput{Repo: repo})
}

// OriginURL implements runner.RepoReader.
func (r RemoteRepo) OriginURL(ctx context.Context, repo string) string {
	out, err := ask[string](ctx, r.q, model.RunnerJobGitReadOrigin, gitInput{Repo: repo})
	if err != nil {
		return ""
	}
	return out
}

// Run implements BranchChecker.
func (r RemoteCheck) Run(ctx context.Context, in CheckInput) (model.BranchCheck, error) {
	return ask[model.BranchCheck](ctx, r.q, model.RunnerJobCheckMerge, in)
}

// note is the text of an error for a result that carries one.
func note(err error) string {
	return strings.TrimPrefix(err.Error(), store.ErrUnavailable.Error()+": ")
}

func (r RemoteState) evaluate(ctx context.Context, repo string, items []gitstate.EvalItem) ([]model.BranchMerge, error) {
	out, err := ask[[]model.BranchMerge](ctx, r.q, model.RunnerJobGitReadMerges, stateInput{Repo: repo, Items: items})
	if err == nil && len(out) != len(items) {
		err = errOddAnswer
	}
	return out, err
}

// Evaluate implements gitstate.Evaluator.
func (r RemoteState) Evaluate(ctx context.Context, repoPath, branch, headSHA string) model.BranchMerge {
	return r.EvaluateMany(ctx, repoPath, []gitstate.EvalItem{{Branch: branch, HeadSHA: headSHA}})[0]
}

// EvaluateMany implements gitstate.BatchEvaluator.
func (r RemoteState) EvaluateMany(ctx context.Context, repoPath string, items []gitstate.EvalItem) []model.BranchMerge {
	if len(items) == 0 {
		return nil
	}
	out, err := r.evaluate(ctx, repoPath, items)
	if err != nil {
		out = make([]model.BranchMerge, len(items))
		for i := range out {
			out[i] = model.BranchMerge{Stage: model.BranchStageBranch, Error: note(err)}
		}
	}
	return out
}

// Standings says for each branch whether its commits are in main.
func (r RemoteState) Standings(ctx context.Context, repoPath string, branches []string) []gitstate.Standing {
	if len(branches) == 0 {
		return nil
	}
	out, err := ask[[]gitstate.Standing](ctx, r.q, model.RunnerJobGitReadStandings, gitInput{Repo: repoPath, Branches: branches})
	if err != nil || len(out) != len(branches) {
		out = make([]gitstate.Standing, len(branches))
		for i := range out {
			out[i].State = model.BranchUnknown
		}
	}
	return out
}

// List implements gitstate.Lister.
func (r RemoteState) List(ctx context.Context, repoPath string, page gitstate.ListPage) gitstate.ListResult {
	out, err := ask[gitstate.ListResult](ctx, r.q, model.RunnerJobGitReadBranches, stateInput{Repo: repoPath, Page: page})
	if err != nil {
		return gitstate.ListResult{Error: note(err)}
	}
	return out
}

// Base implements gitstate.Lister.
func (r RemoteState) Base(ctx context.Context, repoPath, branch string) *model.BranchBase {
	out, err := ask[*model.BranchBase](ctx, r.q, model.RunnerJobGitReadBase, stateInput{Repo: repoPath, Branch: branch})
	if err != nil {
		return nil
	}
	return out
}

// Graph implements gitstate.Grapher.
func (r RemoteState) Graph(ctx context.Context, repoPath string, limit int) gitstate.GraphResult {
	out, err := ask[gitstate.GraphResult](ctx, r.q, model.RunnerJobGitReadGraph, stateInput{Repo: repoPath, Limit: limit})
	if err != nil {
		return gitstate.GraphResult{Error: note(err)}
	}
	return out
}

func (r RemoteState) merged(ctx context.Context, kind string, in stateInput) gitstate.MergedResult {
	out, err := ask[gitstate.MergedResult](ctx, r.q, kind, in)
	if err != nil {
		return gitstate.MergedResult{Error: note(err)}
	}
	return out
}

// Merged implements gitstate.MergedLister.
func (r RemoteState) Merged(ctx context.Context, repoPath string, since, until time.Time) gitstate.MergedResult {
	return r.merged(ctx, model.RunnerJobGitReadMerged, stateInput{Repo: repoPath, Since: since, Until: until})
}

// MergeCommit implements gitstate.MergeReader.
func (r RemoteState) MergeCommit(ctx context.Context, repoPath, sha string) gitstate.MergedResult {
	return r.merged(ctx, model.RunnerJobGitReadCommit, stateInput{Repo: repoPath, Rev: sha})
}

// Place tells the store which machine the answers come from.
func (r RemoteState) Place() string { return r.q.runner() }

// MergedSHAs implements gitstate.MergedSHALister.
func (r RemoteState) MergedSHAs(ctx context.Context, repoPath string, since, until time.Time) ([]string, error) {
	return ask[[]string](ctx, r.q, model.RunnerJobGitReadMergedSHAs, stateInput{Repo: repoPath, Since: since, Until: until})
}

// MainMerge implements gitstate.MergeChecker.
func (r RemoteState) MainMerge(ctx context.Context, repoPath, rev string) (string, error) {
	return ask[string](ctx, r.q, model.RunnerJobGitReadMainMerge, stateInput{Repo: repoPath, Rev: rev})
}

// CommitDate implements gitstate.MergeDater.
func (r RemoteState) CommitDate(ctx context.Context, repoPath, sha string) (time.Time, error) {
	return ask[time.Time](ctx, r.q, model.RunnerJobGitReadCommitDate, stateInput{Repo: repoPath, Rev: sha})
}

// Launch starts the host of a session whose backend is claude or codex. dir is
// where the agent works.
func (r RemoteHosts) Launch(ctx context.Context, sessionID, dir, backend string) error {
	_, err := callRemote(ctx, r.q, remoteCall[none]{
		kind: model.RunnerJobSessionLaunch, in: SessionLaunch{SessionID: sessionID, Dir: dir}, tool: backend,
		confirm: func(ctx context.Context) (none, bool, error) {
			live, err := r.Live(ctx)
			return none{}, slices.Contains(live, sessionID), err
		},
	})
	return err
}

// Stop ends the host of a session.
func (r RemoteHosts) Stop(ctx context.Context, sessionID string) error {
	_, err := ask[none](ctx, r.q, model.RunnerJobSessionStop, sessionInput{SessionID: sessionID})
	return err
}

// Live returns the sessions whose host runs on the runner's machine.
func (r RemoteHosts) Live(ctx context.Context) ([]string, error) {
	return ask[[]string](ctx, r.q, model.RunnerJobSessionHosts, none{})
}
