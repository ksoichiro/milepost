package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

// BranchURLPrefix starts the URL of a finish candidate that is a recorded
// branch, not a pull request: "branch:<name>" (local-merge integration).
const BranchURLPrefix = "branch:"

// Reasons a branch cannot be merged locally (PRStatus.Reason).
const (
	ReasonNotOnMain = "Main checkout is not on main"
	ReasonDirtyMain = "Main checkout has uncommitted changes"
	ReasonNoBranch  = "Branch not found"
)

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

// GitMerger runs git. It never pushes.
type GitMerger struct{}

var _ LocalGit = GitMerger{}

// run returns the combined output; a non-zero exit is reported through code.
func (GitMerger) run(ctx context.Context, repo string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, localMergeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0")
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
	out, code, err := g.run(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return "", err
	}
	if code != 0 || strings.TrimSpace(out) != "main" {
		return ReasonNotOnMain, nil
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

func (g GitMerger) Merge(ctx context.Context, repo, branch string) error {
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
	// Best effort: nothing to abort when git failed before it started merging.
	_, _, _ = g.run(context.WithoutCancel(ctx), repo, "merge", "--abort")
	if err != nil {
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

// localRepo returns the project's repo_path when its integration is
// local-merge, and "" otherwise.
func (m *Manager) localRepo(ctx context.Context, d *model.TaskDetail) (string, error) {
	p, err := m.st.GetProject(ctx, d.Prefix)
	if err != nil {
		return "", err
	}
	if p.Integration != model.IntegrationLocalMerge {
		return "", nil
	}
	if p.RepoPath == nil || *p.RepoPath == "" {
		return "", fmt.Errorf("%w: project %s has no repo_path to merge in", store.ErrInvalid, p.Prefix)
	}
	return *p.RepoPath, nil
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
func (m *Manager) branchCandidates(ctx context.Context, d *model.TaskDetail, repo string) []PRStatus {
	out := []PRStatus{}
	for _, b := range d.Branches {
		if _, ok := sessionBranch(d, b.Branch); !ok || b.Merge.Stage != model.BranchStageBranch {
			continue
		}
		s := PRStatus{URL: BranchURLPrefix + b.Branch, Title: b.Branch, State: "OPEN"}
		reason, err := m.localGit().Reason(ctx, repo, b.Branch)
		if err != nil {
			reason = "Could not check: " + err.Error()
		}
		s.Reason, s.Mergeable = reason, reason == ""
		out = append(out, s)
	}
	return out
}

// mergeBranch merges the candidate "branch:<name>" into the project's main
// checkout.
func (m *Manager) mergeBranch(ctx context.Context, d *model.TaskDetail, u string) error {
	repo, err := m.localRepo(ctx, d)
	if err != nil {
		return err
	}
	if repo == "" {
		return fmt.Errorf("project %s does not use local-merge integration", d.Prefix)
	}
	return m.localGit().Merge(ctx, repo, strings.TrimPrefix(u, BranchURLPrefix))
}
