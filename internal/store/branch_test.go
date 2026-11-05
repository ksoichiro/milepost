package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

// fakeGit answers Evaluate with a fixed result and counts the calls.
type fakeGit struct {
	mu    sync.Mutex
	res   model.BranchMerge
	calls int
	repo  string
}

func (f *fakeGit) Evaluate(_ context.Context, repoPath, _, _ string) model.BranchMerge {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.repo = repoPath
	return f.res
}

func TestRecordBranch(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")

	created, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat/x", AgentID: "a1"})
	if err != nil || !created {
		t.Fatalf("created = %v, err %v", created, err)
	}
	// Same branch again fills in the SHA and keeps the agent ID, silently.
	created, err = s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat/x", HeadSHA: "ABCDEF1234"})
	if err != nil || created {
		t.Fatalf("again: created = %v, err %v", created, err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Branches) != 1 {
		t.Fatalf("branches = %+v", d.Branches)
	}
	b := d.Branches[0]
	if b.Branch != "feat/x" || b.HeadSHA != "abcdef1234" || b.AgentID != "a1" || b.Actor != "me" || b.TaskID != task.ID {
		t.Errorf("branch = %+v", b)
	}
	if b.Merge.Stage != model.BranchStageBranch || b.Merge.Error == "" {
		t.Errorf("merge without repo_path = %+v", b.Merge)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE task_id = ? AND field = 'branch'`, task.ID); n != 1 {
		t.Errorf("activity = %d, want 1", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'branch.added' AND task_id = ?`, task.ID); n != 1 {
		t.Errorf("added events = %d, want 1", n)
	}

	if err := s.RemoveBranch(t.Context(), "me", id, b.ID); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'branch.removed' AND task_id = ?`, task.ID); n != 1 {
		t.Errorf("removed events = %d, want 1", n)
	}
	if err := s.RemoveBranch(t.Context(), "me", id, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second remove err = %v, want ErrNotFound", err)
	}
	d, _ = s.GetTask(t.Context(), id)
	if len(d.Branches) != 0 {
		t.Errorf("branches after remove = %+v", d.Branches)
	}
}

func TestRecordBranchValidation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	for _, in := range []model.RecordBranchInput{
		{Branch: ""}, {Branch: "main"}, {Branch: "master"}, {Branch: "HEAD"},
		{Branch: "-x"}, {Branch: "a b"}, {Branch: "a..b"}, {Branch: "a/"},
		{Branch: "ok", HeadSHA: "abc"}, {Branch: "ok", HeadSHA: strings.Repeat("a", 41)}, {Branch: "ok", HeadSHA: "zzzzzzzz"},
	} {
		if _, err := s.RecordBranch(t.Context(), "me", id, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v, want ErrInvalid", in, err)
		}
	}
	if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, "MOD-9"), model.RecordBranchInput{Branch: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown task err = %v, want ErrNotFound", err)
	}
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "refs/heads/feat/ok", HeadSHA: strings.Repeat("A", 40)}); err != nil {
		t.Errorf("valid input: %v", err)
	}
}

func TestGetTaskComputesMergeState(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &fakeGit{res: model.BranchMerge{Stage: model.BranchStageMerged, MergeCommit: "m1", Tip: "t1", Known: true}}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat"}); err != nil {
		t.Fatal(err)
	}

	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Branches[0].Merge; got.Stage != model.BranchStageMerged || got.MergeCommit != "m1" || fake.repo != repo {
		t.Fatalf("merge = %+v, repo %q", got, fake.repo)
	}

	// Pushed is final: it is stored and git is not asked again.
	fake.res = model.BranchMerge{Stage: model.BranchStagePushed, MergeCommit: "m2", Tip: "t2", Known: true}
	if d, err = s.GetTask(t.Context(), id); err != nil || d.Branches[0].Merge.Stage != model.BranchStagePushed {
		t.Fatalf("pushed read = %+v, %v", d.Branches, err)
	}
	calls := fake.calls
	d, err = s.GetTask(t.Context(), id)
	if err != nil || fake.calls != calls || d.Branches[0].Merge.Stage != model.BranchStagePushed || d.Branches[0].Merge.MergeCommit != "m2" {
		t.Fatalf("final read = %+v, calls %d -> %d, %v", d.Branches[0].Merge, calls, fake.calls, err)
	}
}

func TestExportImportCarriesBranches(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	if _, err := src.RecordBranch(t.Context(), "agent-1", mustDisplayID(t, "AAA-1"),
		model.RecordBranchInput{Branch: "feat/y", HeadSHA: "abcdef1", AgentID: "ag-1"}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bs := snap.Projects[0].Tasks[0].Branches
	if len(bs) != 1 || bs[0].Branch != "feat/y" || bs[0].HeadSHA != "abcdef1" || bs[0].AgentID != "ag-1" || bs[0].Actor != "agent-1" {
		t.Fatalf("exported branches = %+v", bs)
	}
	if snap.Projects[1].Tasks[0].Branches == nil {
		t.Error("tasks without branches should export an empty list, not null")
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Projects[0].Tasks[0].Branches, bs) {
		t.Fatalf("imported branches = %+v, want %+v", got.Projects[0].Tasks[0].Branches, bs)
	}

	// A snapshot without the field (older export) still imports.
	old, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range old.Projects {
		for j := range old.Projects[i].Tasks {
			old.Projects[i].Tasks[j].Branches = nil
		}
	}
	if err := newTestStore(t).Import(t.Context(), old); err != nil {
		t.Fatalf("import without branches: %v", err)
	}

	// Malformed imported branches are rejected.
	bad, _ := src.Export(t.Context())
	bad.Projects[0].Tasks[0].Branches[0].Branch = "main"
	if err := newTestStore(t).Import(t.Context(), bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad branch import err = %v, want ErrInvalid", err)
	}

	// merge_commit must be empty or 7 to 40 hex characters.
	for _, mc := range []string{"zzzzzzz", "abc", strings.Repeat("a", 41), "ABCDEF1"} {
		bad, _ = src.Export(t.Context())
		bad.Projects[0].Tasks[0].Branches[0].MergeCommit = mc
		if err := newTestStore(t).Import(t.Context(), bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("merge_commit %q import err = %v, want ErrInvalid", mc, err)
		}
	}
	ok, _ := src.Export(t.Context())
	ok.Projects[0].Tasks[0].Branches[0].MergeCommit = "abcdef12"
	if err := newTestStore(t).Import(t.Context(), ok); err != nil {
		t.Errorf("valid merge_commit import: %v", err)
	}
}

func TestRecordBranchNewSHAResetsFinalMerge(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &fakeGit{res: model.BranchMerge{Stage: model.BranchStagePushed, MergeCommit: "abcdef1", Tip: "t1", Known: true}}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat", HeadSHA: "1111111"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTask(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	// The same SHA keeps the cached final state and skips git.
	calls := fake.calls
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat", HeadSHA: "1111111"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTask(t.Context(), id); err != nil || fake.calls != calls {
		t.Fatalf("same sha: calls %d -> %d, %v", calls, fake.calls, err)
	}
	// A different SHA drops it, so git is asked again.
	fake.res = model.BranchMerge{Stage: model.BranchStageBranch, Tip: "t2", Known: true}
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat", HeadSHA: "2222222"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || fake.calls != calls+1 || d.Branches[0].Merge.Stage != model.BranchStageBranch {
		t.Fatalf("new sha: calls %d -> %d, merge %+v, %v", calls, fake.calls, d.Branches[0].Merge, err)
	}
}

func TestProjectIntegration(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	if p.Integration != model.IntegrationPR {
		t.Fatalf("default integration = %q", p.Integration)
	}
	lm, bad := model.IntegrationLocalMerge, "squash"
	up, err := s.UpdateProject(t.Context(), "me", "MOD", model.UpdateProjectInput{Integration: &lm})
	if err != nil || up.Integration != lm {
		t.Fatalf("update = %+v, %v", up, err)
	}
	// Other updates keep it.
	name := "renamed"
	if up, err = s.UpdateProject(t.Context(), "me", "MOD", model.UpdateProjectInput{Name: &name}); err != nil || up.Integration != lm {
		t.Fatalf("rename = %+v, %v", up, err)
	}
	if _, err := s.UpdateProject(t.Context(), "me", "MOD", model.UpdateProjectInput{Integration: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update bad err = %v, want ErrInvalid", err)
	}
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "BAD", Name: "b", Integration: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("create bad err = %v, want ErrInvalid", err)
	}
	c, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "LMG", Name: "l", Integration: &lm})
	if err != nil || c.Integration != lm {
		t.Fatalf("create = %+v, %v", c, err)
	}

	// Round trip through export and import.
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	if got, err := dst.GetProject(t.Context(), "LMG"); err != nil || got.Integration != lm {
		t.Errorf("imported = %+v, %v", got, err)
	}
}
