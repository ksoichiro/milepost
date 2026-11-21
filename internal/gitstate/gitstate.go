// Package gitstate works out from git alone how far a recorded branch got:
// still a branch, merged into the local main, or pushed with origin/main.
package gitstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

// DefaultTimeout bounds every single git command.
const DefaultTimeout = 5 * time.Second

// maxMerges caps how many merge commits on main are inspected for one branch.
const maxMerges = 100

// DefaultDeadline bounds one whole Evaluate call across all its git commands.
const DefaultDeadline = 15 * time.Second

// Evaluator reports the merge state of a branch. The store depends on this
// interface so tests above it can use a fake.
type Evaluator interface {
	Evaluate(ctx context.Context, repoPath, branch, headSHA string) model.BranchMerge
}

// Git evaluates branches by running git. The zero value uses DefaultTimeout.
type Git struct {
	// Timeout applies to each git command. Zero means DefaultTimeout.
	Timeout time.Duration
	// Deadline bounds a whole Evaluate call. Zero means DefaultDeadline.
	Deadline time.Duration
}

var _ Evaluator = Git{}

// Evaluate never fails: any git problem yields stage "branch" with Error set,
// so reading a task cannot break because of a broken checkout.
func (g Git) Evaluate(ctx context.Context, repoPath, branch, headSHA string) model.BranchMerge {
	res := model.BranchMerge{Stage: model.BranchStageBranch}
	deadline := g.Deadline
	if deadline <= 0 {
		deadline = DefaultDeadline
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	if repoPath == "" {
		res.Error = "project has no repo_path"
		return res
	}
	tip, err := g.tip(ctx, repoPath, branch, headSHA)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if tip == "" {
		return res
	}
	res.Tip, res.Known = tip, true

	main, err := g.MainBranch(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if ok, err := g.refExists(ctx, repoPath, "refs/heads/"+main); err != nil {
		res.Error = err.Error()
		return res
	} else if !ok {
		res.Error = "branch " + main + " not found"
		return res
	}
	merge, err := g.findMerge(ctx, repoPath, tip, main)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if merge == "" {
		return res
	}
	res.Stage, res.MergeCommit = model.BranchStageMerged, merge

	ok, err := g.refExists(ctx, repoPath, "refs/remotes/origin/"+main)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if !ok {
		return res
	}
	pushed, err := g.isAncestor(ctx, repoPath, merge, "refs/remotes/origin/"+main)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if pushed {
		res.Stage = model.BranchStagePushed
	}
	return res
}

// tip is the branch head if the branch exists, else the recorded SHA. It is
// empty when neither is available.
func (g Git) tip(ctx context.Context, repo, branch, headSHA string) (string, error) {
	out, code, err := g.run(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return "", err
	}
	if code == 0 {
		return strings.TrimSpace(out), nil
	}
	if headSHA == "" {
		return "", nil
	}
	if !isHex(headSHA) {
		return "", fmt.Errorf("invalid head sha %q", headSHA)
	}
	out, code, err = g.run(ctx, repo, "rev-parse", "--verify", "-q", headSHA+"^{commit}")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", nil
	}
	return strings.TrimSpace(out), nil
}

// findMerge returns the first merge commit on main whose second parent holds
// tip and whose first parent does not, which is the merge of this branch.
// Fast-forward and squash merges leave no such commit (a documented limit).
//
// One rev-list lists every commit on main that descends from tip, with its
// parents. A parent "holds tip" exactly when it is tip or in that list, so
// the check needs no further git calls.
func (g Git) findMerge(ctx context.Context, repo, tip, main string) (string, error) {
	out, code, err := g.run(ctx, repo, "rev-list", "--parents", "--ancestry-path", "--reverse", tip+"..refs/heads/"+main)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("git rev-list failed (exit %d)", code)
	}
	holds := map[string]bool{tip: true}
	var merges [][]string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		holds[f[0]] = true
		if len(f) >= 3 {
			merges = append(merges, f)
		}
	}
	for i, f := range merges {
		if i >= maxMerges {
			return "", fmt.Errorf("gave up after checking %d merge commits on %s", maxMerges, main)
		}
		if holds[f[2]] && !holds[f[1]] {
			return f[0], nil
		}
	}
	return "", nil
}

func (g Git) refExists(ctx context.Context, repo, ref string) (bool, error) {
	_, code, err := g.run(ctx, repo, "rev-parse", "--verify", "-q", ref)
	return code == 0, err
}

// isAncestor runs merge-base --is-ancestor: exit 0 is true, 1 is false and
// anything else is an error.
func (g Git) isAncestor(ctx context.Context, repo, a, b string) (bool, error) {
	_, code, err := g.run(ctx, repo, "merge-base", "--is-ancestor", a, b)
	if err != nil {
		return false, err
	}
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("git merge-base failed (exit %d)", code)
}

// run executes git without a shell. A non-zero exit is reported through code,
// while err covers failures to run git at all and timeouts.
func (g Git) run(ctx context.Context, repo string, args ...string) (string, int, error) {
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	// Reads must not take index locks or wait for credentials.
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	err := cmd.Run()
	if err == nil {
		return stdout.String(), 0, nil
	}
	if ctx.Err() != nil {
		return "", -1, fmt.Errorf("git %s timed out (limit %s per command)", args[0], timeout)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stdout.String(), ee.ExitCode(), nil
	}
	return "", -1, fmt.Errorf("run git: %w", err)
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func errGit(cmd string, code int) error {
	return fmt.Errorf("git %s failed (exit %d)", cmd, code)
}
