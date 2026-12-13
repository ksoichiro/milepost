package store

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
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

// listerGit adds the Lister methods to fakeGit.
type listerGit struct {
	fakeGit
	list gitstate.ListResult
	base *model.BranchBase
	// pager, when set, answers List per page. pages records the requests.
	pager func(gitstate.ListPage) gitstate.ListResult
	pages []gitstate.ListPage
}

func (f *listerGit) List(_ context.Context, _ string, page gitstate.ListPage) gitstate.ListResult {
	f.pages = append(f.pages, page)
	if f.pager != nil {
		return f.pager(page)
	}
	return f.list
}
func (f *listerGit) Base(context.Context, string, string) *model.BranchBase {
	if f.base == nil {
		return nil
	}
	b := *f.base
	return &b
}

func TestListProjectBranches(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &listerGit{
		fakeGit: fakeGit{res: model.BranchMerge{Stage: model.BranchStageMerged, MergeCommit: "m1", Tip: "t1", Known: true}},
		list: gitstate.ListResult{Branches: []gitstate.Branch{
			{Name: "pre", Tip: "p1", Merge: model.BranchMerge{Stage: model.BranchStageBranch, Known: true},
				Base: &model.BranchBase{Branch: "main", Commit: "c0", TaskIDs: []string{}}},
			{Name: "dep", Tip: "d1", Worktree: "/wt/dep", Merge: model.BranchMerge{Stage: model.BranchStageBranch, Known: true},
				Base: &model.BranchBase{Branch: "pre", Commit: "p1", TaskIDs: []string{}}},
			{Name: "manual", Tip: "x1", Merge: model.BranchMerge{Stage: model.BranchStageBranch, Known: true}},
		}, Names: map[string]bool{"main": true, "pre": true, "dep": true, "manual": true}},
		base: &model.BranchBase{Branch: "pre", Commit: "p1", TaskIDs: []string{}},
	}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "first"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "second"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "third"})
	for id, branch := range map[string]string{"MOD-1": "pre", "MOD-2": "dep", "MOD-3": "gone"} {
		if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, id), model.RecordBranchInput{Branch: branch}); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.ListProjectBranches(t.Context(), "MOD", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.RepoPath != repo || got.Error != "" || len(got.Branches) != 4 {
		t.Fatalf("got %+v", got)
	}
	by := map[string]model.ProjectBranch{}
	for _, b := range got.Branches {
		by[b.Name] = b
	}
	if b := by["dep"]; !b.Exists || b.Worktree != "/wt/dep" || len(b.Tasks) != 1 || b.Tasks[0].DisplayID != "MOD-2" ||
		b.Base == nil || b.Base.Branch != "pre" || !reflect.DeepEqual(b.Base.TaskIDs, []string{"MOD-1"}) {
		t.Errorf("dep = %+v base=%+v", b, b.Base)
	}
	if b := by["manual"]; !b.Exists || len(b.Tasks) != 0 {
		t.Errorf("manual = %+v", b)
	}
	// A recorded branch that git no longer has is judged from the record.
	if b := by["gone"]; b.Exists || b.Merge.Stage != model.BranchStageMerged || len(b.Tasks) != 1 || b.Tasks[0].DisplayID != "MOD-3" {
		t.Errorf("gone = %+v", b)
	}

	// The task detail gets the base and the prerequisite task.
	d, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-2"))
	if err != nil {
		t.Fatal(err)
	}
	if b := d.Branches[0].Base; b == nil || b.Branch != "pre" || !reflect.DeepEqual(b.TaskIDs, []string{"MOD-1"}) {
		t.Errorf("task base = %+v", b)
	}
}

func TestListProjectBranchesNotes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	s.SetGitState(&listerGit{list: gitstate.ListResult{Error: "git for-each-ref failed (exit 128)"}})
	mustProject(t, s, "MOD")
	got, err := s.ListProjectBranches(t.Context(), "MOD", "", 0)
	if err != nil || got.Error == "" || got.Branches == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := s.ListProjectBranches(t.Context(), "NOPE", "", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project err = %v", err)
	}
}

func TestListProjectBranchesPaging(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	at := time.Unix(1000, 0).UTC()
	branch := func(n string) gitstate.Branch {
		return gitstate.Branch{Name: n, Tip: n + "1", CommittedAt: at, Merge: model.BranchMerge{Stage: model.BranchStageBranch, Known: true}}
	}
	all := []gitstate.Branch{branch("a"), branch("b"), branch("c")}
	fake := &listerGit{fakeGit: fakeGit{res: model.BranchMerge{Stage: model.BranchStageMerged, Known: true}}}
	fake.pager = func(p gitstate.ListPage) gitstate.ListResult {
		res := gitstate.ListResult{Names: map[string]bool{"main": true, "a": true, "b": true, "c": true}}
		if p.Limit <= 0 {
			return res
		}
		rest := all
		if p.After != nil {
			for i, b := range all {
				if b.Name == p.After.Name {
					rest = all[i+1:]
				}
			}
		}
		if len(rest) > p.Limit {
			rest, res.More = rest[:p.Limit], true
		}
		res.Branches = rest
		return res
	}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"x", "y", "z"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: n})
	}
	for id, branch := range map[string]string{"MOD-1": "gone1", "MOD-2": "gone2", "MOD-3": "a"} {
		if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, id), model.RecordBranchInput{Branch: branch}); err != nil {
			t.Fatal(err)
		}
	}

	// Git branches come first, then the recorded ones whose branch is gone.
	var got []string
	cursor := ""
	for i := 0; i < 10; i++ {
		page, err := s.ListProjectBranches(t.Context(), "MOD", cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Branches) == 0 || len(page.Branches) > 2 {
			t.Fatalf("page %d = %+v", i, page.Branches)
		}
		for _, b := range page.Branches {
			got = append(got, b.Name)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	// Records made within one tick have no fixed order, so only the pages must agree.
	if len(got) == 5 {
		slices.Sort(got[3:])
	}
	if want := []string{"a", "b", "c", "gone1", "gone2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if cursor == "" {
		t.Fatal("no cursor was followed")
	}

	// Exactly full pages must not end with an empty page.
	page, err := s.ListProjectBranches(t.Context(), "MOD", "", 3)
	if err != nil || len(page.Branches) != 3 || page.NextCursor == "" {
		t.Fatalf("page of 3 = %+v, %v", page, err)
	}
	page, err = s.ListProjectBranches(t.Context(), "MOD", page.NextCursor, 3)
	if err != nil || len(page.Branches) != 2 || page.NextCursor != "" {
		t.Fatalf("last page = %+v, %v", page, err)
	}

	for _, c := range []struct {
		cursor string
		limit  int
	}{{"not-a-cursor", 0}, {"", -1}, {"", MaxBranchPage + 1}} {
		if _, err := s.ListProjectBranches(t.Context(), "MOD", c.cursor, c.limit); !errors.Is(err, ErrInvalid) {
			t.Errorf("cursor %q limit %d err = %v, want ErrInvalid", c.cursor, c.limit, err)
		}
	}
}

func TestSetBranchCheck(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &fakeGit{res: model.BranchMerge{Stage: model.BranchStageBranch, Tip: "1111111", Known: true}}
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
	if err != nil || d.Branches[0].Check != nil {
		t.Fatalf("check before any run = %+v, %v", d.Branches[0].Check, err)
	}

	at := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	in := model.BranchCheck{SHA: "1111111", Outcome: model.CheckFailed, Reason: "Command exited with 2",
		Command: "make ci", ExitCode: 2, LogTail: "FAIL\n", FinishedAt: at}
	if err := s.SetBranchCheck(t.Context(), id, "feat", in); err != nil {
		t.Fatal(err)
	}
	d, err = s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Branches[0].Check; got == nil || *got != in || got.Passed() {
		t.Fatalf("check = %+v, want %+v", got, in)
	}

	// A later run replaces the result.
	in = model.BranchCheck{SHA: "1111111", Outcome: model.CheckPassed, Command: "make ci", FinishedAt: at.Add(time.Hour)}
	if err := s.SetBranchCheck(t.Context(), id, "feat", in); err != nil {
		t.Fatal(err)
	}
	d, _ = s.GetTask(t.Context(), id)
	if got := d.Branches[0].Check; got == nil || *got != in || !got.Passed() {
		t.Fatalf("second check = %+v", got)
	}

	// The tip moved: the result is kept for the record but no longer applies.
	fake.mu.Lock()
	fake.res.Tip = "2222222"
	fake.mu.Unlock()
	d, _ = s.GetTask(t.Context(), id)
	if got := d.Branches[0].Check; got == nil || !got.Stale || got.Passed() {
		t.Fatalf("check after the tip moved = %+v, want stale", got)
	}

	if err := s.SetBranchCheck(t.Context(), id, "other", in); !errors.Is(err, ErrNotFound) {
		t.Errorf("unrecorded branch err = %v, want ErrNotFound", err)
	}
	if err := s.SetBranchCheck(t.Context(), id, "feat", model.BranchCheck{Outcome: model.CheckPassed}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no SHA err = %v, want ErrInvalid", err)
	}
	if err := s.SetBranchCheck(t.Context(), id, "feat", model.BranchCheck{SHA: "1111111", Outcome: "maybe"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad outcome err = %v, want ErrInvalid", err)
	}
}

func TestBranchCheckStaleWithoutKnownTip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	s.SetGitState(&fakeGit{})
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBranchCheck(t.Context(), id, "feat", model.BranchCheck{SHA: "1111111", Outcome: model.CheckPassed, FinishedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// Neither git nor the record knows the tip, so nothing says the result applies.
	if got := d.Branches[0].Check; got == nil || !got.Stale {
		t.Fatalf("check = %+v, want stale", got)
	}
	// The recorded head SHA stands in for an unknown git tip.
	if _, err := s.RecordBranch(t.Context(), "me", id, model.RecordBranchInput{Branch: "feat", HeadSHA: "1111111"}); err != nil {
		t.Fatal(err)
	}
	d, _ = s.GetTask(t.Context(), id)
	if got := d.Branches[0].Check; got == nil || got.Stale {
		t.Fatalf("check with recorded tip = %+v, want current", got)
	}
}
