package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func aiSearchFixture(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	manualProject(t, s, "OTH")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "first", Body: ptr("first body")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "second"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "third"})
	mustTask(t, s, "OTH", model.CreateTaskInput{Title: "foreign"})
	return s
}

func TestAISearchLifecycle(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	x, err := s.CreateAISearch(ctx, "owner", "MOD", "  tasks an agent can do  ", "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	if x.State != model.ScanRunning || x.Text != "tasks an agent can do" || x.Project != "MOD" ||
		x.Backend != "claude" || x.Actor != "owner" || len(x.Matches) != 0 || x.FinishedAt != nil {
		t.Fatalf("created = %+v", x)
	}
	got, err := s.FinishAISearch(ctx, x.ID, AISearchResult{
		Query: " priority:P1 ", Judged: true, Remainder: " needs no manual step ", Compared: 2,
		Candidates: []string{"MOD-1", "MOD-2"},
		Matches: []AISearchMatchDraft{
			{ID: "mod-2", Reason: " can be done alone "},
			{ID: "MOD-2", Reason: "repeat"},  // repeated
			{ID: "MOD-3", Reason: "outside"}, // not a candidate
			{ID: "OTH-1", Reason: "foreign"}, // not a candidate
			{ID: "nonsense", Reason: "bad"},  // not an ID
			{ID: "MOD-1", Reason: "also"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.ScanSucceeded || got.Query != "priority:P1" || !got.Judged ||
		got.Remainder != "needs no manual step" || got.Compared != 2 || got.FinishedAt == nil {
		t.Fatalf("finished = %+v", got)
	}
	if len(got.Matches) != 2 || got.Matches[0].DisplayID != "MOD-2" || got.Matches[0].Reason != "can be done alone" ||
		got.Matches[0].Title != "second" || got.Matches[0].TaskID == "" || got.Matches[1].DisplayID != "MOD-1" {
		t.Fatalf("matches = %+v", got.Matches)
	}
	if _, err := s.FinishAISearch(ctx, x.ID, AISearchResult{}); !errors.Is(err, ErrConflict) {
		t.Errorf("second finish = %v, want ErrConflict", err)
	}
	if err := s.FailAISearch(ctx, x.ID, "late"); !errors.Is(err, ErrConflict) {
		t.Errorf("fail after finish = %v, want ErrConflict", err)
	}
	read, err := s.AISearch(ctx, x.ID)
	if err != nil || len(read.Matches) != 2 {
		t.Fatalf("read = %+v, %v", read, err)
	}
	if _, err := s.AISearch(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown = %v, want ErrNotFound", err)
	}
}

func TestAISearchCreateRejects(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	if _, err := s.CreateAISearch(ctx, "owner", "MOD", "  ", "claude", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty text = %v, want ErrInvalid", err)
	}
	if _, err := s.CreateAISearch(ctx, "owner", "MOD", strings.Repeat("x", model.MaxAISearchText+1), "claude", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("long text = %v, want ErrInvalid", err)
	}
	if _, err := s.CreateAISearch(ctx, "owner", "NOPE", "x", "claude", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project = %v, want ErrNotFound", err)
	}
	if _, err := s.CreateAISearch(ctx, "owner", "MOD", "x", "claude", "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown saved filter = %v, want ErrNotFound", err)
	}
}

func TestAISearchFailInterruptAndList(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	a, err := s.CreateAISearch(ctx, "owner", "MOD", "a", "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateAISearch(ctx, "owner", "MOD", "b", "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAISearch(ctx, "owner", "OTH", "c", "claude", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.FailAISearch(ctx, a.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := s.FailAISearch(ctx, "nope", "boom"); !errors.Is(err, ErrNotFound) {
		t.Errorf("fail unknown = %v, want ErrNotFound", err)
	}
	n, err := s.InterruptAISearches(ctx)
	if err != nil || n != 2 {
		t.Fatalf("interrupted = %d, %v, want 2", n, err)
	}
	got, err := s.AISearch(ctx, b.ID)
	if err != nil || got.State != model.ScanFailed || got.Error != "interrupted by a restart" {
		t.Fatalf("interrupted search = %+v, %v", got, err)
	}
	list, err := s.ListAISearches(ctx, "MOD", 0)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].Error != "boom" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list, err := s.ListAISearches(ctx, "MOD", 1); err != nil || len(list) != 1 {
		t.Fatalf("limited list = %+v, %v", list, err)
	}
	if _, err := s.ListAISearches(ctx, "NOPE", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project list = %v, want ErrNotFound", err)
	}
}

func TestAISearchKeepsTheNewest(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	// Older rows are written directly: creating a thousand through the API
	// would be slow and say nothing more.
	if _, err := s.DB().ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO ai_searches (id, project_id, actor, text, state, created_at)
		SELECT printf('OLD%05d', i), (SELECT id FROM projects WHERE prefix = 'MOD'), 'owner', 'old', 'succeeded',
			printf('2020-01-01T00:00:%02d.%06dZ', i / 1000000, i % 1000000) FROM n`, model.AISearchKeep); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAISearch(ctx, "owner", "MOD", "new", "claude", ""); err != nil {
		t.Fatal(err)
	}
	var count, first int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*), SUM(id = 'OLD00001') FROM ai_searches`).Scan(&count, &first); err != nil {
		t.Fatal(err)
	}
	if count != model.AISearchKeep || first != 0 {
		t.Fatalf("kept %d searches (oldest kept: %d); want %d without the oldest", count, first, model.AISearchKeep)
	}
}

func TestSavedFilterFromAISearch(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	x, err := s.CreateAISearch(ctx, "owner", "MOD", "agent can do it", "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.CreateSavedFilter(ctx, model.CreateSavedFilterInput{
		Name: "Agent work", Text: " agent can do it ", Judge: true, SearchID: x.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.Text != "agent can do it" || !f.Judge || f.Query != "" {
		t.Fatalf("saved = %+v", f)
	}
	got, err := s.AISearch(ctx, x.ID)
	if err != nil || !got.Saved {
		t.Fatalf("search after save = %+v, %v", got, err)
	}
	// A run from the chip records the filter it came from.
	again, err := s.CreateAISearch(ctx, "owner", "MOD", f.Text, "claude", f.ID)
	if err != nil || again.SavedFilterID != f.ID {
		t.Fatalf("run from chip = %+v, %v", again, err)
	}
	// Renaming keeps the AI fields.
	name := "Renamed"
	f, err = s.UpdateSavedFilter(ctx, f.ID, model.UpdateSavedFilterInput{Name: &name})
	if err != nil || f.Text != "agent can do it" || !f.Judge {
		t.Fatalf("renamed = %+v, %v", f, err)
	}
	for _, in := range []model.CreateSavedFilterInput{
		{Name: "no query, no judge", Text: "x"},
		{Name: "judge without text", Judge: true},
	} {
		if _, err := s.CreateSavedFilter(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v err = %v, want ErrInvalid", in, err)
		}
	}
	if _, err := s.CreateSavedFilter(ctx, model.CreateSavedFilterInput{Name: "x", Query: "a", SearchID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown search = %v, want ErrNotFound", err)
	}
	// The failed create left nothing behind.
	list, err := s.ListSavedFilters(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("saved filters = %+v, %v", list, err)
	}
	// A deleted filter leaves the search records, without the link.
	if err := s.DeleteSavedFilter(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AISearch(ctx, again.ID); err != nil || got.SavedFilterID != "" {
		t.Fatalf("search after filter delete = %+v, %v", got, err)
	}
}

func TestExportImportKeepsSavedAISearch(t *testing.T) {
	t.Parallel()
	src := aiSearchFixture(t)
	ctx := t.Context()
	if _, err := src.CreateSavedFilter(ctx, model.CreateSavedFilterInput{Name: "AI", Query: "priority:P1", Text: "urgent ones", Judge: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CreateAISearch(ctx, "owner", "MOD", "kept out", "claude", ""); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "kept out") {
		t.Error("the export carries an AI search record")
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(ctx, &back); err != nil {
		t.Fatal(err)
	}
	list, err := dst.ListSavedFilters(ctx)
	if err != nil || len(list) != 1 || list[0].Text != "urgent ones" || !list[0].Judge || list[0].Query != "priority:P1" {
		t.Fatalf("imported = %+v, %v", list, err)
	}
}

func TestAISearchVocabularyAndQueryCheck(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	if _, err := s.CreateLabel(ctx, "owner", "MOD", model.CreateLabelInput{Name: "bug"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.AISearchVocabulary(ctx, "MOD")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Statuses) == 0 || !strings.Contains(strings.Join(v.Statuses, ","), "(todo)") ||
		len(v.Types) == 0 || len(v.Labels) != 1 || v.Labels[0] != "bug" {
		t.Fatalf("vocabulary = %+v", v)
	}
	if err := s.CheckAISearchQuery(ctx, "MOD", "priority:P1 label:bug"); err != nil {
		t.Errorf("valid query: %v", err)
	}
	if err := s.CheckAISearchQuery(ctx, "MOD", "parent:nonsense"); err == nil {
		t.Error("invalid parent accepted")
	}
}

func TestAISearchCandidates(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	if _, err := s.UpdateTask(ctx, "owner", mustDisplayID(t, "MOD-2"), model.UpdateTaskInput{Priority: ptr("P1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddComment(ctx, "owner", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "a note"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.AISearchCandidates(ctx, "MOD", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("candidates = %+v, want the 3 MOD tasks", all)
	}
	var first model.ScanTask
	for _, c := range all {
		if c.DisplayID == "MOD-1" {
			first = c
		}
	}
	if first.Body != "first body" || first.Category == "" || first.Status == "" ||
		len(first.Comments) != 1 || first.Comments[0] != "a note" {
		t.Fatalf("MOD-1 = %+v", first)
	}
	p1, err := s.AISearchCandidates(ctx, "MOD", "priority:P1")
	if err != nil || len(p1) != 1 || p1[0].DisplayID != "MOD-2" || p1[0].Priority != "P1" {
		t.Fatalf("P1 candidates = %+v, %v", p1, err)
	}
}

func TestAISearchStats(t *testing.T) {
	t.Parallel()
	s := aiSearchFixture(t)
	ctx := t.Context()
	f, err := s.CreateSavedFilter(ctx, model.CreateSavedFilterInput{Name: "Small", Query: "open:true", Text: "small", Judge: true})
	if err != nil {
		t.Fatal(err)
	}
	create := func(text, backend, filter string) *model.AISearch {
		t.Helper()
		x, err := s.CreateAISearch(ctx, "owner", "MOD", text, backend, filter)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	finish := func(x *model.AISearch, res AISearchResult) {
		t.Helper()
		if _, err := s.FinishAISearch(ctx, x.ID, res); err != nil {
			t.Fatal(err)
		}
	}
	setTimes := func(x *model.AISearch, created, finished string) {
		t.Helper()
		var fin any
		if finished != "" {
			fin = finished
		}
		if _, err := s.DB().ExecContext(ctx, `UPDATE ai_searches SET created_at = ?, finished_at = ? WHERE id = ?`, created, fin, x.ID); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	at := func(d time.Duration) string { return formatTime(now.Add(-d)) }

	a := create("small", "claude", "")
	finish(a, AISearchResult{Query: "priority:P1", Judged: true, Remainder: "is small", Compared: 2,
		Candidates: []string{"MOD-1", "MOD-2"}, Matches: []AISearchMatchDraft{{ID: "MOD-2", Reason: "tiny"}}})
	setTimes(a, at(3*time.Hour), at(3*time.Hour-10*time.Second))
	b := create("small", "claude", f.ID)
	finish(b, AISearchResult{Query: "priority:P2", Judged: true, Remainder: "is small", Compared: 3,
		Candidates: []string{"MOD-1"}, Matches: []AISearchMatchDraft{{ID: "MOD-1", Reason: "short"}}})
	setTimes(b, at(2*time.Hour), at(2*time.Hour-30*time.Second))
	c := create("p1 tasks", "codex", "")
	finish(c, AISearchResult{Query: "priority:P1"})
	setTimes(c, at(time.Hour), at(time.Hour-20*time.Second))
	if _, err := s.CreateSavedFilter(ctx, model.CreateSavedFilterInput{Name: "P1", Query: "priority:P1", SearchID: c.ID}); err != nil {
		t.Fatal(err)
	}
	d := create("broken", "claude", "")
	if err := s.FailAISearch(ctx, d.ID, "timeout"); err != nil {
		t.Fatal(err)
	}
	setTimes(d, at(50*time.Minute), at(50*time.Minute-40*time.Second))
	e := create("broken again", "claude", "")
	if err := s.FailAISearch(ctx, e.ID, "timeout"); err != nil {
		t.Fatal(err)
	}
	setTimes(e, at(40*time.Minute), at(40*time.Minute-40*time.Second))
	old := create("old", "claude", "")
	finish(old, AISearchResult{Query: "type:Bug"})
	setTimes(old, at(10*24*time.Hour), at(10*24*time.Hour-time.Second))
	running := create("still", "claude", "")
	setTimes(running, at(time.Minute), "")
	if _, err := s.CreateAISearch(ctx, "owner", "OTH", "foreign", "claude", ""); err != nil {
		t.Fatal(err)
	}

	st, err := s.AISearchStats(ctx, "MOD", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.Searches != 7 || st.Succeeded != 4 || st.Failed != 2 || st.Running != 1 ||
		st.FilterOnly != 2 || st.Judged != 2 || st.Saved != 1 || st.FromSavedFilter != 1 {
		t.Fatalf("totals = %+v", st)
	}
	if st.Oldest == nil || st.Newest == nil || !st.Oldest.Before(*st.Newest) {
		t.Errorf("range = %v..%v", st.Oldest, st.Newest)
	}
	// Finished: 10, 30, 20, 40, 40, 1 seconds.
	if st.LongestSeconds != 40 || st.AverageSeconds < 23.4 || st.AverageSeconds > 23.6 {
		t.Errorf("durations = avg %v, longest %v", st.AverageSeconds, st.LongestSeconds)
	}
	if len(st.Backends) != 2 || st.Backends[0] != (model.AISearchCount{Key: "claude", Count: 6}) ||
		st.Backends[1] != (model.AISearchCount{Key: "codex", Count: 1}) {
		t.Errorf("backends = %+v", st.Backends)
	}
	if len(st.Conditions) != 6 {
		t.Fatalf("conditions = %+v", st.Conditions)
	}
	small := st.Conditions[0]
	if small.Text != "small" || small.Count != 2 || small.Judged != 2 || small.FromSavedFilter != 1 || small.Saved ||
		len(small.Queries) != 2 || small.LastAt.IsZero() {
		t.Errorf("first condition = %+v", small)
	}
	// Same count: the newest first.
	if st.Conditions[1].Text != "still" || st.Conditions[1].Queries == nil {
		t.Errorf("second condition = %+v", st.Conditions[1])
	}
	var p1 *model.AISearchCondition
	for i := range st.Conditions {
		if st.Conditions[i].Text == "p1 tasks" {
			p1 = &st.Conditions[i]
		}
	}
	if p1 == nil || !p1.Saved || len(p1.Queries) != 1 || p1.Queries[0] != "priority:P1" {
		t.Errorf("saved condition = %+v", p1)
	}
	if len(st.JudgedSearches) != 2 || st.JudgedSearches[0].ID != b.ID || st.JudgedSearches[0].Remainder != "is small" ||
		st.JudgedSearches[0].Compared != 3 || len(st.JudgedSearches[0].Matches) != 1 ||
		st.JudgedSearches[0].Matches[0].DisplayID != "MOD-1" || st.JudgedSearches[0].Matches[0].Reason != "short" ||
		st.JudgedSearches[1].Matches[0].Title != "second" {
		t.Errorf("judged = %+v", st.JudgedSearches)
	}
	if len(st.Failures) != 1 || st.Failures[0].Error != "timeout" || st.Failures[0].Count != 2 || st.Failures[0].LastAt.IsZero() {
		t.Errorf("failures = %+v", st.Failures)
	}

	week, err := s.AISearchStats(ctx, "MOD", 7, 0)
	if err != nil || week.Searches != 6 {
		t.Fatalf("7 days = %+v, %v", week, err)
	}
	newest, err := s.AISearchStats(ctx, "MOD", 0, 2)
	if err != nil || newest.Searches != 2 || newest.Running != 1 || newest.Failed != 1 {
		t.Fatalf("newest 2 = %+v, %v", newest, err)
	}
	empty, err := s.AISearchStats(ctx, "OTH", 0, 0)
	if err != nil || empty.Searches != 1 || empty.Conditions == nil || empty.JudgedSearches == nil ||
		empty.Failures == nil || empty.Backends == nil {
		t.Fatalf("other project = %+v, %v", empty, err)
	}
	if _, err := s.AISearchStats(ctx, "NOPE", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project = %v, want ErrNotFound", err)
	}
}
