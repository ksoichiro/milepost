package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/gitstate"
	"github.com/ksoichiro/fuda/internal/model"
)

// grapherGit adds the Grapher method to fakeGit.
type grapherGit struct {
	fakeGit
	graph  gitstate.GraphResult
	limits []int
}

func (f *grapherGit) Graph(_ context.Context, _ string, limit int) gitstate.GraphResult {
	f.limits = append(f.limits, limit)
	return f.graph
}

func TestProjectBranchGraph(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	at := time.Unix(1000, 0).UTC()
	fake := &grapherGit{
		fakeGit: fakeGit{res: model.BranchMerge{Stage: model.BranchStageMerged, Known: true}},
		graph: gitstate.GraphResult{
			Commits: []model.GraphCommit{
				{SHA: "a2a2a2a", Parents: []string{"a1a1a1a", "f1f1f1f"}, Subject: "merge feat", CommittedAt: at},
				{SHA: "f1f1f1f", Parents: []string{"a1a1a1a"}, Subject: "feat work", CommittedAt: at},
				{SHA: "a1a1a1a", Parents: []string{"a0a0a0a"}, Subject: "base", CommittedAt: at},
			},
			Truncated: true,
			Refs: []gitstate.Branch{
				{Name: "main", Tip: "a2a2a2a", Subject: "merge feat", CommittedAt: at},
				{Name: "feat", Tip: "f1f1f1f", Subject: "feat work", CommittedAt: at, Worktree: "/wt/feat"},
			},
		},
	}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"feat task", "gone placed", "gone older", "gone no sha"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	records := map[string]model.RecordBranchInput{
		"MOD-1": {Branch: "feat"},
		"MOD-2": {Branch: "placed", HeadSHA: "a1a1a1a"},
		"MOD-3": {Branch: "older", HeadSHA: "bbbbbbb"},
		"MOD-4": {Branch: "nosha"},
	}
	for id, in := range records {
		if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, id), in); err != nil {
			t.Fatal(err)
		}
	}
	callsBefore := fake.calls

	got, err := s.ProjectBranchGraph(t.Context(), "MOD", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.limits) != 1 || fake.limits[0] != DefaultGraphCommits {
		t.Fatalf("limits = %v", fake.limits)
	}
	if got.RepoPath != repo || got.Error != "" || !got.Truncated || len(got.Commits) != 3 {
		t.Fatalf("got %+v", got)
	}
	by := map[string]model.ProjectBranch{}
	for _, b := range got.Branches {
		by[b.Name] = b
	}
	if len(got.Branches) != 3 {
		t.Fatalf("labels = %+v", got.Branches)
	}
	if b := by["main"]; !b.Exists || b.Tip != "a2a2a2a" || b.Merge.Known || len(b.Tasks) != 0 {
		t.Errorf("main = %+v", b)
	}
	if b := by["feat"]; !b.Exists || b.Tip != "f1f1f1f" || b.Worktree != "/wt/feat" || b.Merge.Stage != model.BranchStageMerged ||
		len(b.Tasks) != 1 || b.Tasks[0].DisplayID != "MOD-1" || b.Base != nil {
		t.Errorf("feat = %+v", b)
	}
	if b := by["placed"]; b.Exists || b.Tip != "a1a1a1a" || b.Merge.Stage != model.BranchStageMerged || len(b.Tasks) != 1 {
		t.Errorf("placed = %+v", b)
	}
	// main is not judged; feat and placed are.
	if n := fake.calls - callsBefore; n != 2 {
		t.Errorf("evaluate calls = %d", n)
	}
	unplaced := map[string]model.ProjectBranch{}
	for _, b := range got.Unplaced {
		unplaced[b.Name] = b
	}
	if len(got.Unplaced) != 2 || unplaced["older"].Tip != "bbbbbbb" || unplaced["nosha"].Tip != "" ||
		unplaced["older"].Exists || len(unplaced["nosha"].Tasks) != 1 || unplaced["older"].Merge.Known {
		t.Errorf("unplaced = %+v", got.Unplaced)
	}
}

func TestProjectBranchGraphBoundsAndNotes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &grapherGit{graph: gitstate.GraphResult{Error: "git log failed (exit 128)"}}
	s.SetGitState(fake)
	mustProject(t, s, "MOD")
	got, err := s.ProjectBranchGraph(t.Context(), "MOD", 5)
	if err != nil || got.Error == "" || got.Commits == nil || got.Branches == nil || got.Unplaced == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if fake.limits[0] != 5 {
		t.Errorf("limits = %v", fake.limits)
	}
	for _, n := range []int{-1, MaxGraphCommits + 1} {
		if _, err := s.ProjectBranchGraph(t.Context(), "MOD", n); !errors.Is(err, ErrInvalid) {
			t.Errorf("limit %d err = %v", n, err)
		}
	}
	if _, err := s.ProjectBranchGraph(t.Context(), "NOPE", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project err = %v", err)
	}
	// An evaluator without Graph says so.
	plain := newTestStore(t)
	plain.SetGitState(&fakeGit{})
	mustProject(t, plain, "MOD")
	if got, err := plain.ProjectBranchGraph(t.Context(), "MOD", 0); err != nil || got.Error == "" {
		t.Errorf("plain = %+v, %v", got, err)
	}
}
