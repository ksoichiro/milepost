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

// mergedGit adds the MergedLister method to fakeGit.
type mergedGit struct {
	fakeGit
	res          gitstate.MergedResult
	since, until time.Time
}

func (f *mergedGit) Merged(_ context.Context, _ string, since, until time.Time) gitstate.MergedResult {
	f.since, f.until = since, until
	return f.res
}

// shaGit adds the MergedSHALister method to fakeGit.
type shaGit struct {
	fakeGit
	shas         []string
	since, until time.Time
}

func (f *shaGit) MergedSHAs(_ context.Context, _ string, since, until time.Time) ([]string, error) {
	f.since, f.until = since, until
	return f.shas, nil
}

func TestListProjectSummariesSkipsMergedReviewOffProjects(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &shaGit{shas: []string{"c1", "c2"}}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "OFF", Name: "off", RepoPath: &repo, MergedReviewEnabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "ONN", Name: "on", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, p := range got {
		counts[p.Prefix] = p.UnreviewedMergedCount
	}
	if counts["OFF"] != 0 || counts["ONN"] != 2 {
		t.Fatalf("counts = %v, want OFF 0, ONN 2", counts)
	}
}

func TestProjectMergedReviewEnabledRoundTrips(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	if !p.MergedReviewEnabled {
		t.Error("default should be on")
	}
	p, err := s.UpdateProject(t.Context(), "o", "MOD", model.UpdateProjectInput{MergedReviewEnabled: ptr(false)})
	if err != nil || p.MergedReviewEnabled {
		t.Fatalf("off: %+v, %v", p, err)
	}
	p, err = s.UpdateProject(t.Context(), "o", "MOD", model.UpdateProjectInput{Name: ptr("renamed")})
	if err != nil || p.MergedReviewEnabled {
		t.Errorf("omitted must leave it off: %+v, %v", p, err)
	}
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	q, err := dst.GetProject(t.Context(), "MOD")
	if err != nil || q.MergedReviewEnabled {
		t.Errorf("import must keep it off: %+v, %v", q, err)
	}
}

func TestListProjectSummariesCountsUnreviewedMerges(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	fake := &shaGit{shas: []string{"c1", "c2", "c3"}}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	seedTasks(t, s, "NOREPO", 0)
	if _, err := s.db.Exec(`INSERT INTO merge_reviews (project_id, merge_commit, verdict, note, actor, created_at, updated_at)
		SELECT id, 'c1', 'ok', '', 'me', ?, ? FROM projects WHERE prefix = 'MOD'`, nowString(), nowString()); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, p := range got {
		counts[p.Prefix] = p.UnreviewedMergedCount
	}
	if counts["MOD"] != 2 || counts["NOREPO"] != 0 {
		t.Fatalf("counts = %v, want MOD 2, NOREPO 0", counts)
	}
	// The window is the last seven days, today included.
	today := time.Now().In(time.Local)
	wantStart := time.Date(today.Year(), today.Month(), today.Day()-6, 0, 0, 0, 0, time.Local)
	if !fake.since.Equal(wantStart) || fake.until.Before(today) {
		t.Fatalf("range = %v..%v", fake.since, fake.until)
	}
}

func TestClassifyMergedFiles(t *testing.T) {
	t.Parallel()
	patterns := model.DefaultInstructionPaths
	tests := []struct {
		name        string
		files       []string
		kinds       []string
		instruction []string
	}{
		{"none", nil, []string{}, []string{}},
		{"instruction wins over docs", []string{"CLAUDE.md"}, []string{"instruction"}, []string{"CLAUDE.md"}},
		{"nested skill", []string{"plugins/x/SKILL.md"}, []string{"instruction"}, []string{"plugins/x/SKILL.md"}},
		{"docs dir and md", []string{"docs/a.txt", "README.md"}, []string{"docs"}, []string{}},
		{"web", []string{"web/src/a.ts"}, []string{"web"}, []string{}},
		{"go files", []string{"internal/a.go", "go.mod", "cmd/go.sum"}, []string{"go"}, []string{}},
		{"other", []string{"Makefile", "scripts/a.sh"}, []string{"other"}, []string{}},
		{"fixed order", []string{"Makefile", "a.go", "web/a.ts", "docs/a.md", "AGENTS.md"},
			[]string{"instruction", "docs", "web", "go", "other"}, []string{"AGENTS.md"}},
	}
	for _, tc := range tests {
		kinds, instruction := classifyMergedFiles(patterns, tc.files)
		if !reflect.DeepEqual(kinds, tc.kinds) || !reflect.DeepEqual(instruction, tc.instruction) {
			t.Errorf("%s: got %v %v, want %v %v", tc.name, kinds, instruction, tc.kinds, tc.instruction)
		}
	}
}

func TestMergedRange(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 23, 10, 0, 0, 0, time.Local)
	day := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.Local) }
	tests := []struct {
		from, to   string
		start, end time.Time
		bad        bool
	}{
		{"", "", day(17), day(23), false},
		{"2026-11-20", "2026-11-21", day(20), day(21), false},
		{"2026-11-20", "", day(20), day(20), false},
		{"", "2026-11-21", day(21), day(21), false},
		{"2026-11-21", "2026-11-20", time.Time{}, time.Time{}, true},
		{"yesterday", "", time.Time{}, time.Time{}, true},
		{"2026-11-20", "x", time.Time{}, time.Time{}, true},
	}
	for _, tc := range tests {
		start, end, err := mergedRange(now, tc.from, tc.to)
		if tc.bad {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("%q..%q: err = %v", tc.from, tc.to, err)
			}
			continue
		}
		if err != nil || !start.Equal(tc.start) || !end.Equal(tc.end) {
			t.Errorf("%q..%q: got %v %v %v", tc.from, tc.to, start, end, err)
		}
	}
}

func TestCompareRisk(t *testing.T) {
	t.Parallel()
	low := model.MergedRisk{}
	ordered := []model.MergedRisk{
		low,
		{NotDocsOnly: true},
		{Changes: 5},
		{Changes: 5, NotDocsOnly: true},
		{Changes: 1, NoTask: true},
		{Instruction: true},
	}
	for i := 1; i < len(ordered); i++ {
		if compareRisk(ordered[i-1], ordered[i]) >= 0 || compareRisk(ordered[i], ordered[i-1]) <= 0 {
			t.Errorf("%+v should be below %+v", ordered[i-1], ordered[i])
		}
	}
	if compareRisk(low, model.MergedRisk{}) != 0 {
		t.Error("equal risks must compare equal")
	}
}

func TestProjectMerged(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	at := func(h int) time.Time { return time.Date(2026, 11, 22, h, 0, 0, 0, time.Local).UTC() }
	fake := &mergedGit{res: gitstate.MergedResult{
		WebURL: "https://github.com/o/r",
		Commits: []gitstate.MergedCommit{
			{SHA: "a1", Subject: "Merge pull request #7 from o/feat-x", MergedAt: at(9), Files: []string{"internal/a.go"}, FileCount: 1, Additions: 10, Deletions: 2},
			{SHA: "a2", Subject: "Merge branch 'untracked'", MergedAt: at(10), Files: []string{"docs/a.md"}, FileCount: 1, Additions: 1},
			{SHA: "a3", Subject: "Merge branch 'rules'", MergedAt: at(8), Files: []string{"CLAUDE.md", "web/a.ts"}, FileCount: 2, Additions: 3},
			{SHA: "a4", Subject: "Merge branch 'untracked2'", MergedAt: at(11), Files: []string{"web/b.ts"}, FileCount: 1, Additions: 1},
		},
	}}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "feature"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "rules task"})
	if _, err := s.LinkPullRequest(t.Context(), "me", mustDisplayID(t, "MOD-1"), model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, "MOD-2"), model.RecordBranchInput{Branch: "rules"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.ProjectMerged(t.Context(), "MOD", "2026-11-22", "2026-11-22", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.From != "2026-11-22" || got.To != "2026-11-22" || got.RepoPath != repo || got.Error != "" {
		t.Fatalf("list = %+v", got)
	}
	// The range handed to git is the whole last day.
	if !fake.since.Equal(time.Date(2026, 11, 22, 0, 0, 0, 0, time.Local)) ||
		!fake.until.Equal(time.Date(2026, 11, 22, 23, 59, 59, 0, time.Local)) {
		t.Fatalf("range = %v..%v", fake.since, fake.until)
	}
	var order []string
	for _, it := range got.Items {
		order = append(order, it.SHA)
	}
	// Instruction first, then no task (newest first), then the task with a larger diff.
	if want := []string{"a3", "a4", "a2", "a1"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	by := map[string]model.MergedItem{}
	for _, it := range got.Items {
		by[it.SHA] = it
	}
	a1 := by["a1"]
	if a1.MergedAt.Location() != time.Local {
		t.Errorf("merged time location = %v, want server location %v", a1.MergedAt.Location(), time.Local)
	}
	if a1.Branch != "feat-x" || len(a1.Tasks) != 1 || a1.Tasks[0].DisplayID != "MOD-1" || len(a1.PullRequests) != 1 ||
		a1.Diff != (model.MergedDiff{Files: 1, Additions: 10, Deletions: 2}) || a1.RevertCommand != "git revert -m 1 a1" ||
		a1.Review != nil || !reflect.DeepEqual(a1.Kinds, []string{"go"}) {
		t.Fatalf("a1 = %+v", a1)
	}
	a2 := by["a2"]
	if len(a2.Tasks) != 0 || !a2.Risk.NoTask || a2.Risk.NotDocsOnly || a2.Branch != "untracked" {
		t.Fatalf("a2 = %+v", a2)
	}
	a3 := by["a3"]
	if !a3.Risk.Instruction || !reflect.DeepEqual(a3.InstructionFiles, []string{"CLAUDE.md"}) ||
		!reflect.DeepEqual(a3.Kinds, []string{"instruction", "web"}) || len(a3.Tasks) != 1 || a3.Tasks[0].DisplayID != "MOD-2" {
		t.Fatalf("a3 = %+v", a3)
	}
}

func TestProjectMergedNotes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m"}); err != nil {
		t.Fatal(err)
	}
	// A git that cannot list merges.
	s.SetGitState(&fakeGit{})
	got, err := s.ProjectMerged(t.Context(), "MOD", "", "", "")
	if err != nil || got.Error == "" || got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	// A note from git leaves the items empty and the response ok.
	s.SetGitState(&mergedGit{res: gitstate.MergedResult{Error: "project has no repo_path"}})
	got, err = s.ProjectMerged(t.Context(), "MOD", "", "", "")
	if err != nil || got.Error != "project has no repo_path" || len(got.Items) != 0 || got.From == "" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := s.ProjectMerged(t.Context(), "MOD", "bad", "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.ProjectMerged(t.Context(), "NOPE", "", "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
