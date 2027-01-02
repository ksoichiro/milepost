package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
)

// This file is the runner's side of the operations of agent sessions: what a
// job asks for and what does it. The server's side is in remote_place.go, the
// interfaces the manager uses, and remote_queue.go, how a call becomes a job.

// ErrBaseMissing means the branch a stacked task starts from is not on the
// machine that makes the worktree.
var ErrBaseMissing = errors.New("base branch not found")

// RemoteExecutor does the operations of agent sessions on a runner's machine.
type RemoteExecutor struct {
	Worktrees Worktrees
	Git       LocalGit
	GitHub    func() GitHubClient
	Check     BranchChecker
	Repos     runner.RepoReader
	State     gitstate.Git
	// CreateRepo makes the repository of a project and returns its directory.
	CreateRepo func(ctx context.Context, in RepoCreate) (string, error)
	// Hosts is nil on the server's own machine, whose sessions the manager
	// starts itself.
	Hosts *HostSet
	// Terminals starts the hosts of terminals, nil like Hosts.
	Terminals *HostSet
}

// The payloads. Each kind reads the fields it needs and nothing else: none of
// them is run as a command, except the merge check the owner wrote.
type (
	gitInput struct {
		Repo     string   `json:"repo,omitempty"`
		Path     string   `json:"path,omitempty"`
		Branch   string   `json:"branch,omitempty"`
		Branches []string `json:"branches,omitempty"`
		Base     string   `json:"base,omitempty"`
		// File is a path inside the worktree at Path.
		File string `json:"file,omitempty"`
		// Tip is the commit the branch has to be at for a merge.
		Tip string `json:"tip,omitempty"`
	}
	stateInput struct {
		Repo   string              `json:"repo"`
		Rev    string              `json:"rev,omitempty"`
		Items  []gitstate.EvalItem `json:"items,omitempty"`
		Page   gitstate.ListPage   `json:"page,omitzero"`
		Limit  int                 `json:"limit,omitempty"`
		Since  time.Time           `json:"since,omitzero"`
		Until  time.Time           `json:"until,omitzero"`
		Branch string              `json:"branch,omitempty"`
	}
	ghInput struct {
		URL    string  `json:"url"`
		Method string  `json:"method,omitempty"`
		Head   string  `json:"head,omitempty"`
		Runs   []int64 `json:"runs,omitempty"`
	}
	worktreeInput struct {
		// The enum is for internal/compat: an older runner refuses a step it
		// does not know, so a new one is a break like a new kind of job.
		Step string `json:"step" enum:"initial_commit,create,recreate,restore,copy_files,remove,pr_merged,merged,force,empty,under_root,resolve,measure,free_space"`
		// Repo is empty for a job any runner of the project may take: each has
		// the repository at its own path, which comes with the claim.
		Repo string `json:"repo,omitempty"`
		// Owner names the work, so that a second try can remove what a first
		// one that was cut off left behind.
		Owner       string   `json:"owner,omitempty"`
		Task        string   `json:"task,omitempty"`
		From        Base     `json:"from,omitzero"`
		Path        string   `json:"path,omitempty"`
		Paths       []string `json:"paths,omitempty"`
		Branch      string   `json:"branch,omitempty"`
		BaseCommit  string   `json:"base_commit,omitempty"`
		Name        string   `json:"name,omitempty"`
		Description string   `json:"description,omitempty"`
		Files       []string `json:"files,omitempty"`
		Into        string   `json:"into,omitempty"`
		Delete      bool     `json:"delete,omitempty"`
		IsWorktree  bool     `json:"is_worktree,omitempty"`
	}
	worktreeOutput struct {
		Worktree Worktree  `json:"worktree,omitzero"`
		Warnings []string  `json:"warnings,omitempty"`
		Made     bool      `json:"made,omitempty"`
		Freed    int64     `json:"freed,omitempty"`
		Found    bool      `json:"found,omitempty"`
		Paths    []string  `json:"paths,omitempty"`
		Usage    DiskUsage `json:"usage,omitzero"`
		Free     uint64    `json:"free,omitempty"`
		Total    uint64    `json:"total,omitempty"`
	}
	fileDiff struct {
		Status string `json:"status"`
		Diff   string `json:"diff"`
	}
	// wirePR carries the fields of a PRStatus that its API form leaves out.
	wirePR struct {
		PRStatus
		Size    model.DiffSize `json:"size"`
		HeadSHA string         `json:"head_sha"`
		Checks  string         `json:"checks"`
		Author  string         `json:"author"`
		Owner   string         `json:"owner"`
	}
	sessionInput struct {
		SessionID string `json:"session_id"`
	}
	// RepoCreate asks for the repository of a project.
	RepoCreate = model.RepoCreate
	none       struct{}
)

// Steps of the worktree jobs.
const (
	stepInitialCommit = "initial_commit"
	stepCreate        = "create"
	stepRecreate      = "recreate"
	stepRestore       = "restore"
	stepCopyFiles     = "copy_files"

	stepRemove    = "remove"
	stepPRMerged  = "pr_merged"
	stepMerged    = "merged"
	stepForce     = "force"
	stepEmpty     = "empty"
	stepUnderRoot = "under_root"
	stepResolve   = "resolve"
	stepMeasure   = "measure"
	stepFreeSpace = "free_space"
)

func toWire(s PRStatus) wirePR {
	return wirePR{PRStatus: s, Size: s.Size, HeadSHA: s.HeadSHA, Checks: s.Checks, Author: s.Author, Owner: s.Owner}
}

func (w wirePR) status() PRStatus {
	s := w.PRStatus
	s.Size, s.HeadSHA, s.Checks, s.Author, s.Owner = w.Size, w.HeadSHA, w.Checks, w.Author, w.Owner
	return s
}

// remoteReply is the result of a job. An operation that failed for a reason
// the server acts on is a job that succeeded, so that the reason keeps its kind.
type remoteReply struct {
	Error  *remoteError    `json:"error,omitempty"`
	Output json.RawMessage `json:"output,omitempty"`
}

type remoteError struct {
	Code    string `json:"code,omitempty" enum:"dirty,tip_moved,base_missing,not_found,conflict,invalid"`
	Message string `json:"message"`
}

// remoteCodes are the errors that callers compare with errors.Is. The specific
// ones come first.
var remoteCodes = []struct {
	code string
	err  error
}{
	{"dirty", ErrWorktreeDirty},
	{"tip_moved", ErrTipMoved},
	{"base_missing", ErrBaseMissing},
	{"not_found", store.ErrNotFound},
	{"conflict", store.ErrConflict},
	{"invalid", store.ErrInvalid},
}

func encodeError(err error) *remoteError {
	out := &remoteError{Message: err.Error()}
	for _, c := range remoteCodes {
		if errors.Is(err, c.err) {
			out.Code = c.code
			break
		}
	}
	return out
}

// wireError is an error of the runner, with its text there and its kind here.
type wireError struct {
	msg  string
	kind error
}

func (e *wireError) Error() string { return e.msg }
func (e *wireError) Unwrap() error { return e.kind }

func (e *remoteError) decode() error {
	for _, c := range remoteCodes {
		if c.code == e.Code {
			return &wireError{msg: e.Message, kind: c.err}
		}
	}
	return errors.New(e.Message)
}

// remoteOp is an operation with the types of its payload and its output.
type remoteOp struct {
	in, out reflect.Type
	run     func(ctx context.Context, e *RemoteExecutor, job model.RunnerClaimedJob) (any, error)
}

func op[In, Out any](fn func(e *RemoteExecutor, ctx context.Context, in In) (Out, error)) *remoteOp {
	return opWithJob(func(e *RemoteExecutor, ctx context.Context, _ model.RunnerClaimedJob, in In) (Out, error) {
		return fn(e, ctx, in)
	})
}

// opWithJob is op for an operation that needs more of the job than its payload.
func opWithJob[In, Out any](fn func(e *RemoteExecutor, ctx context.Context, job model.RunnerClaimedJob, in In) (Out, error)) *remoteOp {
	return &remoteOp{
		in: reflect.TypeFor[In](), out: reflect.TypeFor[Out](),
		run: func(ctx context.Context, e *RemoteExecutor, job model.RunnerClaimedJob) (any, error) {
			var in In
			if err := json.Unmarshal(job.Payload, &in); err != nil {
				return nil, fmt.Errorf("read the job's payload: %w", err)
			}
			return fn(e, ctx, job, in)
		},
	}
}

// RemoteJobTypes returns the types of every kind of job in remoteOps.
func RemoteJobTypes() map[string]runner.JobTypes {
	out := make(map[string]runner.JobTypes, len(remoteOps))
	for kind, o := range remoteOps {
		out[kind] = runner.JobTypes{Payload: o.in, Result: reflect.TypeFor[remoteReply](), Output: o.out}
	}
	return out
}

// remoteOps is what a runner can be asked to do for agent sessions.
var remoteOps = map[string]*remoteOp{
	model.RunnerJobGitFetch: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (none, error) {
		e.Worktrees.Fetch(ctx, in.Repo)
		return none{}, nil
	}),
	model.RunnerJobGitReadDir: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (none, error) {
		return none{}, e.Repos.CheckDir(ctx, in.Path)
	}),
	model.RunnerJobGitReadMain: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (string, error) {
		return e.Repos.MainBranch(ctx, in.Repo)
	}),
	model.RunnerJobGitReadOrigin: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (string, error) {
		return e.Repos.OriginURL(ctx, in.Repo), nil
	}),
	model.RunnerJobGitReadWorktree: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (WorktreeState, error) {
		return e.Worktrees.Check(ctx, in.Path)
	}),
	model.RunnerJobGitReadWorktrees: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) ([]Worktree, error) {
		return e.Worktrees.ListLinked(ctx, in.Repo)
	}),
	model.RunnerJobGitReadTip: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (string, error) {
		return e.Worktrees.BranchTip(ctx, in.Path, in.Branch)
	}),
	model.RunnerJobGitReadChanges: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) ([]Change, error) {
		return e.Worktrees.Changes(ctx, in.Path, in.Base)
	}),
	model.RunnerJobGitReadFileDiff: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (fileDiff, error) {
		status, diff, err := e.Worktrees.FileDiff(ctx, in.Path, in.Base, in.File)
		return fileDiff{status, diff}, err
	}),
	model.RunnerJobGitReadFile: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (FileContent, error) {
		return e.Worktrees.ReadFile(ctx, in.Path, in.File)
	}),
	model.RunnerJobGitReadTree: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (WorktreeFiles, error) {
		return e.Worktrees.Files(ctx, in.Path)
	}),
	model.RunnerJobGitReadReason: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (string, error) {
		return e.Git.Reason(ctx, in.Repo, in.Branch)
	}),
	model.RunnerJobGitReadFiles: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) ([]string, error) {
		g, err := implements[BranchFiles](e.Git)
		if err != nil {
			return nil, err
		}
		return g.ChangedFiles(ctx, in.Repo, in.Branch)
	}),
	model.RunnerJobGitReadMergeFiles: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) ([]string, error) {
		g, err := implements[MergeFiles](e.Git)
		if err != nil {
			return nil, err
		}
		return g.MergedFiles(ctx, in.Repo, in.Rev)
	}),
	model.RunnerJobGitReadDiffSize: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (model.DiffSize, error) {
		g, err := implements[BranchSize](e.Git)
		if err != nil {
			return model.DiffSize{}, err
		}
		return g.DiffSize(ctx, in.Repo, in.Branch)
	}),
	model.RunnerJobGitMerge: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) (none, error) {
		if in.Tip == "" {
			return none{}, e.Git.Merge(ctx, in.Repo, in.Branch)
		}
		g, err := implements[TipMerger](e.Git)
		if err != nil {
			return none{}, err
		}
		return none{}, g.MergeTip(ctx, in.Repo, in.Branch, in.Tip)
	}),

	model.RunnerJobGitReadMerges: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) ([]model.BranchMerge, error) {
		return e.State.EvaluateMany(ctx, in.Repo, in.Items), nil
	}),
	model.RunnerJobGitReadStandings: op(func(e *RemoteExecutor, ctx context.Context, in gitInput) ([]gitstate.Standing, error) {
		return e.State.Standings(ctx, in.Repo, in.Branches), nil
	}),
	model.RunnerJobGitReadBranches: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (gitstate.ListResult, error) {
		return e.State.List(ctx, in.Repo, in.Page), nil
	}),
	model.RunnerJobGitReadBase: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (*model.BranchBase, error) {
		return e.State.Base(ctx, in.Repo, in.Branch), nil
	}),
	model.RunnerJobGitReadGraph: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (gitstate.GraphResult, error) {
		return e.State.Graph(ctx, in.Repo, in.Limit), nil
	}),
	model.RunnerJobGitReadMerged: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (gitstate.MergedResult, error) {
		return e.State.Merged(ctx, in.Repo, in.Since, in.Until), nil
	}),
	model.RunnerJobGitReadMergedSHAs: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) ([]string, error) {
		return e.State.MergedSHAs(ctx, in.Repo, in.Since, in.Until)
	}),
	model.RunnerJobGitReadMainMerge: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (string, error) {
		return e.State.MainMerge(ctx, in.Repo, in.Rev)
	}),
	model.RunnerJobGitReadCommit: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (gitstate.MergedResult, error) {
		return e.State.MergeCommit(ctx, in.Repo, in.Rev), nil
	}),
	model.RunnerJobGitReadCommitDate: op(func(e *RemoteExecutor, ctx context.Context, in stateInput) (time.Time, error) {
		return e.State.CommitDate(ctx, in.Repo, in.Rev)
	}),

	model.RunnerJobGHReadView: op(func(e *RemoteExecutor, ctx context.Context, in ghInput) (wirePR, error) {
		s, err := e.GitHub().View(ctx, in.URL)
		return toWire(s), err
	}),
	model.RunnerJobGHReadCheck: op(func(e *RemoteExecutor, ctx context.Context, in ghInput) (model.PRCheck, error) {
		return e.GitHub().Check(ctx, in.URL)
	}),
	model.RunnerJobGHReadFiles: op(func(e *RemoteExecutor, ctx context.Context, in ghInput) ([]string, error) {
		g, err := implements[PRFiles](e.GitHub())
		if err != nil {
			return nil, err
		}
		return g.Files(ctx, in.URL)
	}),
	model.RunnerJobGHReadMergeCommit: op(func(e *RemoteExecutor, ctx context.Context, in ghInput) (string, error) {
		g, err := implements[PRMergeCommit](e.GitHub())
		if err != nil {
			return "", err
		}
		return g.MergeCommit(ctx, in.URL)
	}),
	model.RunnerJobGHMerge: op(func(e *RemoteExecutor, ctx context.Context, in ghInput) (none, error) {
		if in.Head == "" {
			return none{}, e.GitHub().Merge(ctx, in.URL, in.Method)
		}
		g, err := implements[HeadMerger](e.GitHub())
		if err != nil {
			return none{}, err
		}
		return none{}, g.MergeHead(ctx, in.URL, in.Method, in.Head)
	}),
	model.RunnerJobGHRerun: op(func(e *RemoteExecutor, ctx context.Context, in ghInput) (none, error) {
		return none{}, e.GitHub().Rerun(ctx, in.URL, in.Runs)
	}),

	model.RunnerJobCheckMerge: op(func(e *RemoteExecutor, ctx context.Context, in CheckInput) (model.BranchCheck, error) {
		return e.Check.Run(ctx, in)
	}),
	model.RunnerJobRepoCreate: op(func(e *RemoteExecutor, ctx context.Context, in RepoCreate) (string, error) {
		return e.CreateRepo(ctx, in)
	}),
	model.RunnerJobDiskReport: op((*RemoteExecutor).disk),
	model.RunnerJobWorktreeCreate: opWithJob(func(e *RemoteExecutor, ctx context.Context, job model.RunnerClaimedJob, in worktreeInput) (worktreeOutput, error) {
		if in.Repo = cmp.Or(in.Repo, job.RepoPath); in.Repo == "" {
			return worktreeOutput{}, errors.New("this runner has no path to the project's repository")
		}
		return e.create(ctx, in)
	}),
	model.RunnerJobWorktreeClean: op(func(e *RemoteExecutor, ctx context.Context, in worktreeInput) (out worktreeOutput, err error) {
		out.Freed, out.Found, err = e.Worktrees.CleanIgnored(ctx, in.Path, in.Files)
		return out, err
	}),
	model.RunnerJobWorktreeRemove: op((*RemoteExecutor).remove),

	model.RunnerJobSessionLaunch: op(func(e *RemoteExecutor, ctx context.Context, in SessionLaunch) (none, error) {
		if e.Hosts == nil {
			return none{}, errNoHosts
		}
		return none{}, e.Hosts.Launch(ctx, in)
	}),
	model.RunnerJobSessionStop: op(func(e *RemoteExecutor, ctx context.Context, in sessionInput) (none, error) {
		if e.Hosts == nil {
			return none{}, errNoHosts
		}
		return none{}, e.Hosts.Stop(ctx, in.SessionID)
	}),
	model.RunnerJobSessionHosts: op(func(e *RemoteExecutor, _ context.Context, _ none) ([]string, error) {
		if e.Hosts == nil {
			return nil, errNoHosts
		}
		return e.Hosts.Live()
	}),
	model.RunnerJobTerminalOpen: op(func(e *RemoteExecutor, ctx context.Context, in terminalLaunch) (none, error) {
		if e.Terminals == nil {
			return none{}, errors.New("this runner does not open terminals")
		}
		return none{}, e.Terminals.Launch(ctx, SessionLaunch{SessionID: in.TerminalID, Dir: in.Dir, Token: in.Token})
	}),
}

var errNoHosts = errors.New("this runner does not start agent sessions")

// implements returns g as the optional interface T.
func implements[T any](g any) (T, error) {
	t, ok := g.(T)
	if !ok {
		return t, errors.New("this runner cannot do that")
	}
	return t, nil
}

// Handles reports whether the kind is an operation of agent sessions.
func (e *RemoteExecutor) Handles(kind string) bool { return remoteOps[kind] != nil }

// Sessions returns the sessions whose host runs here, or false when this
// runner cannot say.
func (e *RemoteExecutor) Sessions() ([]string, bool) {
	if e.Hosts == nil {
		return nil, false
	}
	live, err := e.Hosts.Live()
	if err != nil {
		slog.Warn("runner: could not list the agent hosts", "err", err)
	}
	return live, err == nil
}

// KeepFiles removes the session files that are older than retention, in the
// background and once an hour at most.
func (e *RemoteExecutor) KeepFiles(retention time.Duration) {
	if e.Hosts != nil {
		e.Hosts.keepFiles(retention)
	}
}

// Do runs a job. The error is for a job that gave no answer.
func (e *RemoteExecutor) Do(ctx context.Context, job model.RunnerClaimedJob) (json.RawMessage, error) {
	do := remoteOps[job.Kind]
	if do == nil {
		return nil, fmt.Errorf("unknown operation %q", job.Kind)
	}
	out, err := do.run(ctx, e, job)
	if cerr := ctx.Err(); cerr != nil && err != nil {
		// What was cut off says nothing about the repository.
		return nil, cerr
	}
	if err != nil {
		return json.Marshal(remoteReply{Error: encodeError(err)})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode the result: %w", err)
	}
	return json.Marshal(remoteReply{Output: b})
}

func (e *RemoteExecutor) create(ctx context.Context, in worktreeInput) (out worktreeOutput, err error) {
	w := e.Worktrees
	switch in.Step {
	case stepInitialCommit:
		out.Made, err = w.EnsureInitialCommit(ctx, in.Repo, in.Name, in.Description)
	case stepCreate:
		w.Owner = in.Owner
		// Another runner can have made the base branch.
		w.OriginBase = true
		if err = w.RemoveOwned(ctx, in.Repo); err == nil {
			out.Worktree, err = w.CreateFrom(ctx, in.Repo, in.Task, in.From)
		}
	case stepRecreate:
		out.Worktree, out.Warnings, err = w.Recreate(ctx, in.Repo, in.Path, in.Branch)
	case stepRestore:
		out.Worktree, out.Warnings, err = w.Restore(ctx, in.Repo, in.Path, in.Branch, in.BaseCommit)
	case stepCopyFiles:
		out.Warnings = w.CopyLocalFiles(ctx, in.Repo, in.Path, in.Files)
	default:
		err = fmt.Errorf("unknown step %q", in.Step)
	}
	return out, err
}

func (e *RemoteExecutor) remove(ctx context.Context, in worktreeInput) (none, error) {
	w := e.Worktrees
	switch in.Step {
	case stepRemove:
		return none{}, w.Remove(ctx, in.Repo, in.Path, in.Branch, in.Delete)
	case stepPRMerged:
		return none{}, w.RemovePRMerged(ctx, in.Repo, in.Path, in.Branch, in.Into)
	case stepMerged:
		return none{}, w.RemoveMerged(ctx, in.Repo, in.Path, in.Branch, in.Into)
	case stepForce:
		return none{}, w.RemoveForce(ctx, in.Repo, in.Path, in.Branch)
	case stepEmpty:
		return none{}, w.RemoveEmpty(ctx, in.Path)
	}
	return none{}, fmt.Errorf("unknown step %q", in.Step)
}

func (e *RemoteExecutor) disk(ctx context.Context, in worktreeInput) (out worktreeOutput, err error) {
	w := e.Worktrees
	switch in.Step {
	case stepUnderRoot:
		out.Paths, err = w.ListUnderRoot(ctx)
	case stepResolve:
		out.Paths, err = w.ResolvePaths(ctx, in.Paths)
	case stepMeasure:
		out.Usage, err = w.Measure(ctx, in.Path, in.IsWorktree)
	case stepFreeSpace:
		out.Free, out.Total = w.FreeSpace(ctx)
	default:
		err = fmt.Errorf("unknown step %q", in.Step)
	}
	return out, err
}
