package store

import (
	"context"
	"fmt"

	"github.com/ksoichiro/fuda/internal/gitstate"
	"github.com/ksoichiro/fuda/internal/model"
)

// Commit counts of ProjectBranchGraph. One git log reads them, so the bound
// is about what a screen can draw, not about git cost.
const (
	DefaultGraphCommits = 300
	MaxGraphCommits     = 1000
)

// ProjectBranchGraph describes the commit graph of a project's local
// branches with the branches as labels. limit 0 uses DefaultGraphCommits.
// Git problems are notes in the result, never errors.
func (s *Store) ProjectBranchGraph(ctx context.Context, prefix string, limit int) (*model.BranchGraph, error) {
	if limit == 0 {
		limit = DefaultGraphCommits
	}
	if limit < 0 || limit > MaxGraphCommits {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalid, MaxGraphCommits)
	}
	p, records, order, err := s.projectBranchRecords(ctx, prefix)
	if err != nil {
		return nil, err
	}
	out := &model.BranchGraph{Commits: []model.GraphCommit{}, Branches: []model.ProjectBranch{},
		Unplaced: []model.ProjectBranch{}}
	if p.RepoPath != nil {
		out.RepoPath = *p.RepoPath
	}
	g, ok := s.git.(gitstate.Grapher)
	if !ok {
		out.Error = "branch graph is not available"
		return out, nil
	}
	// Judging the labels costs a few git commands each, like a list page.
	ctx, cancel := context.WithTimeout(ctx, gitstate.ListDeadline)
	defer cancel()
	res := g.Graph(ctx, out.RepoPath, limit)
	out.Error = res.Error
	out.Truncated = res.Truncated
	if res.Commits != nil {
		out.Commits = res.Commits
	}
	judge := func(name, sha string) model.BranchMerge {
		if ctx.Err() != nil {
			return model.BranchMerge{Stage: model.BranchStageBranch, Error: "not judged: the branch graph took too long"}
		}
		return s.git.Evaluate(ctx, out.RepoPath, name, sha)
	}
	exists := map[string]bool{}
	for _, b := range res.Refs {
		exists[b.Name] = true
		at := b.CommittedAt
		pb := model.ProjectBranch{Name: b.Name, Exists: true, Tip: b.Tip, Subject: b.Subject, CommittedAt: &at,
			Worktree: b.Worktree, Tasks: branchTasks(records[b.Name])}
		// main is what the others merge into; it has no merge state of its own.
		if b.Name == "main" {
			pb.Merge = model.BranchMerge{Stage: model.BranchStageBranch, Tip: b.Tip}
		} else {
			pb.Merge = judge(b.Name, "")
		}
		out.Branches = append(out.Branches, pb)
	}
	// A failed read has no refs either: listing every record as gone would
	// bury the note.
	if res.Error != "" {
		return out, nil
	}
	inGraph := map[string]model.GraphCommit{}
	for _, c := range out.Commits {
		inGraph[c.SHA] = c
	}
	for _, name := range order {
		if exists[name] {
			continue
		}
		sha := recordedHead(records[name])
		c, placed := inGraph[sha]
		if !placed {
			// There can be hundreds of these, so they are not judged.
			out.Unplaced = append(out.Unplaced, model.ProjectBranch{Name: name, Tip: sha, Tasks: branchTasks(records[name])})
			continue
		}
		at := c.CommittedAt
		out.Branches = append(out.Branches, model.ProjectBranch{Name: name, Tip: sha, Subject: c.Subject,
			CommittedAt: &at, Merge: judge(name, sha), Tasks: branchTasks(records[name])})
	}
	return out, nil
}
