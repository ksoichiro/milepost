package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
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
			Main: "main",
			Commits: []model.GraphCommit{
				{SHA: "a2a2a2a", Parents: []string{"a1a1a1a", "f1f1f1f"}, Subject: "merge feat", CommittedAt: at},
				{SHA: "f1f1f1f", Parents: []string{"a1a1a1a"}, Subject: "feat work", CommittedAt: at},
				{SHA: "a1a1a1a", Parents: []string{"a0a0a0a"}, Subject: "base", CommittedAt: at},
			},
			Truncated: true,
			Tags:      []model.GraphTag{{Name: "v1.0", SHA: "a1a1a1a"}},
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
	if len(got.Tags) != 1 || got.Tags[0].Name != "v1.0" || got.Tags[0].SHA != "a1a1a1a" {
		t.Errorf("tags = %+v", got.Tags)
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

func TestProjectBranchGraphCommitTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	at := time.Unix(1000, 0).UTC()
	commit := func(sha, subject string) model.GraphCommit {
		return model.GraphCommit{SHA: sha, Parents: []string{}, Subject: subject, CommittedAt: at}
	}
	fake := &grapherGit{
		fakeGit: fakeGit{res: model.BranchMerge{Stage: model.BranchStageBranch, Known: true}},
		graph: gitstate.GraphResult{
			Main:   "main",
			WebURL: "https://github.com/owner/repo",
			Commits: []model.GraphCommit{
				commit("c1c1c1c", "Merge pull request #12 from owner/feat-a"),
				commit("c2c2c2c", "fix: thing (#13)"),
				commit("c3c3c3c", "Merge branch 'feat-b'"),
				commit("c4c4c4c", "squashed work"),
				commit("c5c5c5c", "Merge branch 'feat-d' into main"),
			},
			Refs: []gitstate.Branch{{Name: "feat-d", Tip: "c5c5c5c", CommittedAt: at}},
		},
	}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t"})
	}
	prs := map[string]string{
		"MOD-1": "https://github.com/owner/repo/pull/12",
		// The same number in another repository is not this project's.
		"MOD-3": "https://github.com/other/x/pull/13",
	}
	for id, u := range prs {
		if _, err := s.LinkPullRequest(t.Context(), "me", mustDisplayID(t, id), model.LinkPullRequestInput{URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	for id, b := range map[string]string{"MOD-2": "feat-a", "MOD-4": "feat-b", "MOD-5": "feat-c", "MOD-6": "feat-d"} {
		if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, id), model.RecordBranchInput{Branch: b}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`UPDATE task_branches SET merge_commit = 'c4c4c4c' WHERE branch = 'feat-c'`); err != nil {
		t.Fatal(err)
	}

	got, err := s.ProjectBranchGraph(t.Context(), "MOD", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.WebURL != "https://github.com/owner/repo" {
		t.Errorf("web url = %q", got.WebURL)
	}
	ids := func(c model.GraphCommit) []string {
		out := []string{}
		for _, task := range c.Tasks {
			out = append(out, task.DisplayID)
		}
		return out
	}
	want := [][]string{{"MOD-1", "MOD-2"}, {}, {"MOD-4"}, {"MOD-5"}, {}}
	for i, c := range got.Commits {
		if !reflect.DeepEqual(ids(c), want[i]) {
			t.Errorf("commit %s tasks = %v, want %v", c.Subject, ids(c), want[i])
		}
		if c.PullRequests == nil {
			t.Errorf("commit %s pull requests = nil", c.Subject)
		}
	}
	if p := got.Commits[0].PullRequests; len(p) != 1 || p[0].Number != 12 || p[0].URL != prs["MOD-1"] {
		t.Errorf("pull requests = %+v", p)
	}
	if p := got.Commits[1].PullRequests; len(p) != 0 {
		t.Errorf("other repository's pull request = %+v", p)
	}
}
