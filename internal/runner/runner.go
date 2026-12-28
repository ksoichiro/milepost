// Package runner is the seam between the server and the machine that holds the
// repositories. A runner is where an operation runs: the server decides what to
// do and records the result, and the runner does it and reports back. Callers
// do not know which runner they use.
//
// This package holds the read-only repository operations that several packages
// need. The other operations have their interface next to their caller:
// refine.Runner and refine.Workspace for AI runs, agent.WorktreeRunner,
// agent.BranchChecker, agent.LocalGit, agent.GitHub and agent.Spawner for
// agent sessions, and gitstate.Evaluator for the merge state of branches.
package runner

import (
	"context"
	"errors"
	"os"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/repourl"
)

// RepoReader answers questions about a project's checkout without changing it.
type RepoReader interface {
	// CheckDir returns nil when path is a directory on the runner's machine,
	// else why it is not.
	CheckDir(ctx context.Context, path string) error
	// MainBranch names the branch the repository merges into. It fails when it
	// cannot tell.
	MainBranch(ctx context.Context, repo string) (string, error)
	// OriginURL returns the GitHub URL of the repository's origin remote, or ""
	// when there is none.
	OriginURL(ctx context.Context, repo string) string
}

// Local is the Local Runner: it works on the server's own machine.
type Local struct{}

var _ RepoReader = Local{}

// CheckDir implements RepoReader.
func (Local) CheckDir(_ context.Context, path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return errors.New("not a directory")
	}
	return nil
}

// MainBranch implements RepoReader.
func (Local) MainBranch(ctx context.Context, repo string) (string, error) {
	return gitstate.Git{}.MainBranch(ctx, repo)
}

// OriginURL implements RepoReader.
func (Local) OriginURL(ctx context.Context, repo string) string {
	return repourl.Origin(ctx, repo)
}
