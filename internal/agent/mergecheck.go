package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/gitenv"
	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// DefaultCheckTimeout bounds one auto-merge check. It includes the time the
// command waits in the repository's test-load guard (up to 10 minutes for
// this repository), which leaves the tests themselves 20 minutes or more.
const DefaultCheckTimeout = 30 * time.Minute

// CheckLogTailBytes is how much of the end of the output a check keeps:
// enough for the failing test and its summary, small enough for a comment.
const CheckLogTailBytes = 4096

// checkWaitDelay is how long a check waits for its output pipes after the
// process group was killed.
const checkWaitDelay = 5 * time.Second

// Reasons of a check result (BranchCheck.Reason).
const (
	ReasonCheckPassed    = "Check command passed"
	ReasonCheckDocsOnly  = "Documentation-only change, check command not run"
	ReasonCheckNoCommand = "No check command is set for the project"
	ReasonCheckWorktree  = "Could not create the check worktree"
	ReasonCheckMerge     = "Merge into the main branch failed"
)

// Reasons of a check that reads the pull request's GitHub CI instead of
// running the project's command (BranchCheck.Reason).
const (
	ReasonCIPassed   = "GitHub CI passed"
	ReasonCIDocsOnly = "GitHub CI not required for a documentation-only change"
	ReasonCINotRun   = "GitHub CI has not run for this head yet"
	ReasonCIPending  = "GitHub CI is still running"
	ReasonCIFailing  = "GitHub CI is failing"
)

// MergeCheck runs the auto-merge check of a branch (gated auto-merge design,
// section 4): it merges the branch tip into the main branch in a throwaway
// detached worktree and runs the project's check command there, so the check
// covers what the merge will produce. The main checkout is never touched, so
// no repoLocks lock is taken.
type MergeCheck struct {
	// Dir holds the throwaway worktrees; "" means the system's temporary
	// directory.
	Dir string
	// Timeout bounds the command; zero means DefaultCheckTimeout.
	Timeout time.Duration
}

// CheckInput is what one check runs on.
type CheckInput struct {
	Repo, Branch, Command string
	// Remote is set for a pull request: origin is fetched, and origin's copy
	// of the branch is merged into origin's main branch, which is what GitHub
	// merges.
	Remote bool
}

// Run checks the branch and returns the result for its current tip. Failing
// to merge or to pass counts as a failed result, not an error. The error is
// for a branch that cannot be found, a main branch that cannot be told, and a
// canceled ctx: there is no tip, or no result, to record then.
func (c MergeCheck) Run(ctx context.Context, in CheckInput) (model.BranchCheck, error) {
	g := GitMerger{}
	if in.Remote {
		Worktrees{}.Fetch(ctx, in.Repo)
	}
	main, err := gitstate.Git{}.MainBranch(ctx, in.Repo)
	if err != nil {
		return model.BranchCheck{}, err
	}
	mainRefs := []string{"refs/heads/" + main}
	branchRefs := []string{"refs/heads/" + in.Branch}
	if in.Remote {
		mainRefs = append([]string{"refs/remotes/origin/" + main}, mainRefs...)
		branchRefs = append([]string{"refs/remotes/origin/" + in.Branch}, branchRefs...)
	}
	tip, err := resolveFirst(ctx, in.Repo, branchRefs)
	if err != nil {
		return model.BranchCheck{}, fmt.Errorf("%w: branch %s not found", store.ErrNotFound, in.Branch)
	}
	base, err := resolveFirst(ctx, in.Repo, mainRefs)
	if err != nil {
		return model.BranchCheck{}, fmt.Errorf("main branch %s not found", main)
	}
	res := model.BranchCheck{SHA: tip, ExitCode: -1}
	done := func(outcome, reason string) (model.BranchCheck, error) {
		res.Outcome, res.Reason, res.FinishedAt = outcome, reason, time.Now().UTC()
		return res, nil
	}

	// A file list git cannot give leaves the change unclassified, so the
	// command runs: only a known documentation-only change skips it.
	if files, err := g.changedBetween(ctx, in.Repo, base, tip); err == nil && model.ClassifyChange(files) == model.ChangeDocs {
		res.ExitCode = 0
		return done(model.CheckSkipped, ReasonCheckDocsOnly)
	}
	command := strings.TrimSpace(in.Command)
	if command == "" {
		return done(model.CheckFailed, ReasonCheckNoCommand)
	}

	dir, cleanup, out, err := c.worktree(ctx, in.Repo, base)
	if err != nil {
		res.LogTail = tail(out)
		return done(model.CheckFailed, ReasonCheckWorktree)
	}
	defer cleanup()
	// The merge commit is thrown away with the worktree, so it is neither
	// signed nor run through hooks: a passphrase prompt or a hook that needs a
	// terminal would hold the check until it times out. A fixed identity
	// covers a server without user.name.
	out, code, err := g.run(ctx, dir, "-c", "commit.gpgsign=false", "-c", "user.name=milepost", "-c", "user.email=milepost@localhost",
		"merge", "--no-ff", "--no-edit", "--no-verify", tip)
	if err != nil || code != 0 {
		if cerr := ctx.Err(); cerr != nil {
			return model.BranchCheck{}, cerr
		}
		res.LogTail = tail(out)
		if err != nil {
			res.LogTail = tail(out + err.Error())
		}
		return done(model.CheckFailed, ReasonCheckMerge)
	}

	res.Command = command
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultCheckTimeout
	}
	exit, timedOut, log := runCheckCommand(ctx, dir, command, timeout)
	if !timedOut && ctx.Err() != nil {
		return model.BranchCheck{}, ctx.Err()
	}
	res.ExitCode, res.LogTail = exit, log
	switch {
	case timedOut:
		res.ExitCode = -1
		return done(model.CheckFailed, fmt.Sprintf("Timed out after %s", timeout))
	case exit != 0:
		return done(model.CheckFailed, fmt.Sprintf("Check command exited with %d", exit))
	}
	return done(model.CheckPassed, ReasonCheckPassed)
}

// resolveFirst returns the commit of the first ref that exists.
func resolveFirst(ctx context.Context, repo string, refs []string) (string, error) {
	for _, ref := range refs {
		out, code, err := GitMerger{}.run(ctx, repo, "rev-parse", "--verify", "-q", ref+"^{commit}")
		if err == nil && code == 0 {
			return strings.TrimSpace(out), nil
		}
	}
	return "", errors.New("not found")
}

// changedBetween lists the files tip changes since it left base.
func (g GitMerger) changedBetween(ctx context.Context, repo, base, tip string) ([]string, error) {
	out, code, err := g.run(ctx, repo, "diff", "--name-only", "-z", base+"..."+tip)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("git diff: %s", strings.TrimSpace(out))
	}
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(f string) bool { return f == "" }), nil
}

// worktree adds a detached worktree at base and returns its directory and a
// function that removes it, whatever state the check left it in.
func (c MergeCheck) worktree(ctx context.Context, repo, base string) (string, func(), string, error) {
	root := c.Dir
	if root == "" {
		root = os.TempDir()
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", nil, err.Error(), err
	}
	dir, err := os.MkdirTemp(root, "check-")
	if err != nil {
		return "", nil, err.Error(), err
	}
	cleanup := func() {
		bg := context.WithoutCancel(ctx)
		_, _, _ = GitMerger{}.run(bg, repo, "worktree", "remove", "--force", "--", dir)
		// remove fails for a worktree git never finished adding.
		_ = os.RemoveAll(dir)
		_, _, _ = GitMerger{}.run(bg, repo, "worktree", "prune")
	}
	out, code, err := GitMerger{}.run(ctx, repo, "worktree", "add", "--detach", "--", dir, base)
	if err == nil && code != 0 {
		err = fmt.Errorf("git worktree add: %s", strings.TrimSpace(out))
	}
	if err != nil {
		cleanup()
		return "", nil, out, err
	}
	return dir, cleanup, "", nil
}

// runCheckCommand runs command with sh in dir and returns its exit status and
// the tail of its output. The whole process group is killed at the timeout:
// make starts children that would otherwise keep running and hold the pipes.
func runCheckCommand(ctx context.Context, dir, command string, timeout time.Duration) (exit int, timedOut bool, log string) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(gitenv.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = checkWaitDelay
	var out tailWriter
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	timedOut = errors.Is(cctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	exit = -1
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
	}
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		out.WriteString(err.Error())
	}
	return exit, timedOut, out.String()
}

// tailWriter keeps the last CheckLogTailBytes bytes written to it.
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	// Trim in batches so a chatty command does not copy on every write.
	if len(w.buf) > 2*CheckLogTailBytes {
		w.buf = append(w.buf[:0], w.buf[len(w.buf)-CheckLogTailBytes:]...)
	}
	return len(p), nil
}

func (w *tailWriter) WriteString(s string) { _, _ = w.Write([]byte(s)) }

func (w *tailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return tail(string(w.buf))
}

// tail returns the last CheckLogTailBytes bytes of s, starting at a whole
// UTF-8 character.
func tail(s string) string {
	if len(s) <= CheckLogTailBytes {
		return s
	}
	s = s[len(s)-CheckLogTailBytes:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// checkSlots holds one slot per project: a check takes it and others of the
// same project wait for it, so the expensive checks of one project never run
// side by side (design section 4).
var checkSlots sync.Map // project ID -> chan struct{}

func takeCheckSlot(ctx context.Context, projectID string) (func(), error) {
	v, _ := checkSlots.LoadOrStore(projectID, make(chan struct{}, 1))
	slot := v.(chan struct{})
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) mergeCheck() MergeCheck {
	c := m.cfg.MergeCheck
	if c.Dir == "" && m.cfg.Worktrees.Root != "" {
		// Hidden, so it is never taken for a project's directory of session
		// worktrees.
		c.Dir = filepath.Join(m.cfg.Worktrees.Root, ".checks")
	}
	return c
}

// RunAutoMergeCheck runs the auto-merge check of a branch recorded on a task
// and stores the result on the branch record, for the tip it ran on. Only one
// check of a project runs at a time; a second one waits until the first ends
// or ctx is done. A local-merge project checks its local branch, a pr project
// origin's copy after a fetch.
func (m *Manager) RunAutoMergeCheck(ctx context.Context, id model.DisplayID, branch string) (model.BranchCheck, error) {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return model.BranchCheck{}, err
	}
	p, err := m.st.GetProject(ctx, d.Prefix)
	if err != nil {
		return model.BranchCheck{}, err
	}
	if !autoMergeOn(p.AutoMerge) {
		return model.BranchCheck{}, fmt.Errorf("%w: auto-merge is off for project %s", store.ErrInvalid, p.Prefix)
	}
	if p.RepoPath == nil || *p.RepoPath == "" {
		return model.BranchCheck{}, fmt.Errorf("%w: project %s has no repo_path to check in", store.ErrInvalid, p.Prefix)
	}
	if err := m.checkRepoPath(*p.RepoPath); err != nil {
		return model.BranchCheck{}, err
	}
	if !slices.ContainsFunc(d.Branches, func(b model.TaskBranch) bool { return b.Branch == branch }) {
		return model.BranchCheck{}, fmt.Errorf("%w: branch %s is not recorded on %s", store.ErrNotFound, branch, d.DisplayID)
	}
	if p.AutoMergeCheckSource == model.CheckSourceGitHubCI {
		return m.runCICheck(ctx, id, d, p, branch)
	}
	release, err := takeCheckSlot(ctx, p.ID)
	if err != nil {
		return model.BranchCheck{}, err
	}
	defer release()
	res, err := m.mergeCheck().Run(ctx, CheckInput{Repo: *p.RepoPath, Branch: branch, Command: p.AutoMergeCheckCommand,
		Remote: p.Integration != model.IntegrationLocalMerge})
	if err != nil {
		return model.BranchCheck{}, err
	}
	// The run may have taken half an hour; its result is stored even when the
	// caller stopped waiting meanwhile.
	if err := m.st.SetBranchCheck(context.WithoutCancel(ctx), id, branch, res); err != nil {
		return model.BranchCheck{}, err
	}
	return res, nil
}

// runCICheck is RunAutoMergeCheck for a project that takes its check result
// from GitHub CI: it reads the open pull request of the branch and stores the
// result for the head GitHub reports. Nothing runs here, so no slot is taken.
// A CI that has not run or is still running is a wait, not a result: it is
// reported as ErrConflict and nothing is stored, so the CI's outcome is not
// pinned to a head it has not finished for.
func (m *Manager) runCICheck(ctx context.Context, id model.DisplayID, d *model.TaskDetail, p *model.Project, branch string) (model.BranchCheck, error) {
	if p.Integration != model.IntegrationPR {
		return model.BranchCheck{}, fmt.Errorf("%w: GitHub CI needs integration %q", store.ErrInvalid, model.IntegrationPR)
	}
	var s PRStatus
	found := false
	for _, pr := range d.PullRequests {
		if b, ok := prBranch(d, pr); !ok || b.Branch != branch {
			continue
		}
		v, err := m.github().View(ctx, pr.URL)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return model.BranchCheck{}, err
		}
		if v.State == "OPEN" {
			s, found = v, true
			break
		}
	}
	if !found || s.HeadSHA == "" {
		return model.BranchCheck{}, fmt.Errorf("%w: no open pull request with a head for branch %s", store.ErrNotFound, branch)
	}
	res := model.BranchCheck{SHA: s.HeadSHA, ExitCode: -1}
	done := func(outcome, reason string) (model.BranchCheck, error) {
		res.Outcome, res.Reason, res.FinishedAt = outcome, reason, time.Now().UTC()
		if err := m.st.SetBranchCheck(context.WithoutCancel(ctx), id, branch, res); err != nil {
			return model.BranchCheck{}, err
		}
		return res, nil
	}
	// The CI workflow does not run for a documentation-only change (the same
	// list), so no CI result is the normal state of one. A file list gh cannot
	// give leaves the change unclassified, so only a known one skips CI.
	if lister, ok := m.github().(PRFiles); ok {
		if files, err := lister.Files(ctx, s.URL); err == nil && model.ClassifyChange(files) == model.ChangeDocs {
			res.ExitCode = 0
			return done(model.CheckSkipped, ReasonCIDocsOnly)
		}
	}
	switch s.Checks {
	case model.PRChecksPassing:
		res.ExitCode = 0
		return done(model.CheckPassed, ReasonCIPassed)
	case model.PRChecksFailing:
		return done(model.CheckFailed, ReasonCIFailing)
	case model.PRChecksPending:
		return model.BranchCheck{}, fmt.Errorf("%w: %s", store.ErrConflict, ReasonCIPending)
	}
	return model.BranchCheck{}, fmt.Errorf("%w: %s", store.ErrConflict, ReasonCINotRun)
}
