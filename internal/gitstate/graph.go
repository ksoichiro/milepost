package gitstate

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

// Grapher reads the commit graph of the local branches. The store looks for
// it on its Evaluator, like Lister.
type Grapher interface {
	Graph(ctx context.Context, repoPath string, limit int) GraphResult
}

// GraphResult is what Graph found. Error is a note, not a failure.
type GraphResult struct {
	// Commits are newest first in topological order.
	Commits []model.GraphCommit
	// Truncated tells that older commits exist behind the last one.
	Truncated bool
	// Refs are all local branches, main included. Merge and Base are unset.
	Refs  []Branch
	Error string
}

var _ Grapher = Git{}

// Graph never fails: a git problem is reported in GraphResult.Error. It reads
// limit commits with one git log, so the cost does not grow with the number
// of branches.
func (g Git) Graph(ctx context.Context, repoPath string, limit int) GraphResult {
	var res GraphResult
	if repoPath == "" {
		res.Error = "project has no repo_path"
		return res
	}
	refs, err := g.refs(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	trees, err := g.worktrees(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
	}
	for _, r := range refs {
		res.Refs = append(res.Refs, Branch{Name: r.name, Tip: r.tip, Subject: r.subject, CommittedAt: r.at, Worktree: trees[r.name]})
	}
	// One commit more than asked tells whether older history exists.
	out, code, err := g.run(ctx, repoPath, "log", "--branches", "--topo-order",
		"-n", strconv.Itoa(limit+1), "--format=%H%x1f%P%x1f%ct%x1f%s")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if code != 0 {
		res.Error = errGit("log", code).Error()
		return res
	}
	res.Commits = []model.GraphCommit{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\x1f", 4)
		if len(f) < 4 {
			continue
		}
		sec, _ := strconv.ParseInt(f[2], 10, 64)
		parents := strings.Fields(f[1])
		if parents == nil {
			parents = []string{}
		}
		res.Commits = append(res.Commits, model.GraphCommit{SHA: f[0], Parents: parents, Subject: f[3],
			CommittedAt: time.Unix(sec, 0).UTC()})
	}
	if len(res.Commits) > limit {
		res.Commits, res.Truncated = res.Commits[:limit], true
	}
	return res
}
