package store

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

var testBlank = regexp.MustCompile(`\*\*\[TBD: ([^\]]+)\]\*\*`)

// testLabels stands in for refine.FindBlanks, which the store cannot import.
func testLabels(body string) []string {
	var out []string
	for _, m := range testBlank.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

// appliedRefinement runs one refinement on the task to the applied state with
// the given proposed body, then sets the task body to current.
func appliedRefinement(t *testing.T, s *Store, id model.DisplayID, proposed, current string) string {
	t.Helper()
	_, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), rc.RefinementID, "T", proposed, nil, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyRefinement(t.Context(), "owner", id, rc.RefinementID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(t.Context(), "owner", id, model.UpdateTaskInput{Body: &current}); err != nil {
		t.Fatal(err)
	}
	return rc.RefinementID
}

func TestRefineAnalysisInputFates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "first"})
	id := mustDisplayID(t, "MOD-1")
	proposed := "**[TBD: which framework]**\n**[TBD: which port]**\n**[TBD: which dir]**"
	current := "**[TBD: which framework]**\n**which port:** 8080 for dev\n"
	appliedRefinement(t, s, id, proposed, current)

	a, err := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.PeriodDays != 7 || a.MaxRuns != 100 || a.State != model.AnalysisRunning {
		t.Errorf("analysis = %+v", a)
	}
	in, err := s.RefineAnalysisInput(t.Context(), a.ID, testLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Refinements) != 1 || in.Blanks != 3 {
		t.Fatalf("input = %+v", in)
	}
	got := in.Refinements[0].Blanks
	want := []model.AnalysisBlank{
		{Label: "which framework", Fate: model.BlankOpen},
		{Label: "which port", Fate: model.BlankAnswered, Answer: "8080 for dev"},
		{Label: "which dir", Fate: model.BlankRemoved},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("blank %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRefineAnalysisInputCutsLongAnswer(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "first"})
	appliedRefinement(t, s, mustDisplayID(t, "MOD-1"), "**[TBD: q]**", "**q:** "+strings.Repeat("あ", 200))
	a, _ := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 0, 0)
	in, err := s.RefineAnalysisInput(t.Context(), a.ID, testLabels)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(in.Refinements[0].Blanks[0].Answer); n > model.MaxAnalysisAnswerBytes || n < model.MaxAnalysisAnswerBytes-3 {
		t.Errorf("answer is %d bytes", n)
	}
}

func TestRefineAnalysisInputWindow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	var rids []string
	for i := 1; i <= 3; i++ {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t"})
		id := mustDisplayID(t, "MOD-"+string(rune('0'+i)))
		rids = append(rids, appliedRefinement(t, s, id, "**[TBD: q]**", "x"))
	}
	// The oldest started 10 days ago, the others today in order.
	old := formatTime(time.Now().Add(-10 * 24 * time.Hour))
	if _, err := s.DB().Exec(`UPDATE refinements SET started_at = ? WHERE id = ?`, old, rids[0]); err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 7, 100)
	in, err := s.RefineAnalysisInput(t.Context(), a.ID, testLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Refinements) != 2 {
		t.Errorf("period: %d refinements, want 2", len(in.Refinements))
	}
	if err := s.FailRefineAnalysis(t.Context(), a.ID, "x"); err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 30, 1)
	in, err = s.RefineAnalysisInput(t.Context(), b.ID, testLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Refinements) != 1 {
		t.Errorf("max_runs: %d refinements, want 1", len(in.Refinements))
	}
}

func TestRefineAnalysisInputSkipsUnappliedAndBlankless(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	appliedRefinement(t, s, mustDisplayID(t, "MOD-1"), "no blank here", "x")
	// Succeeded but never applied.
	_, rc, err := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), rc.RefinementID, "T", "**[TBD: q]**", nil, "c"); err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 0, 0)
	in, err := s.RefineAnalysisInput(t.Context(), a.ID, testLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Refinements) != 0 || in.Blanks != 0 {
		t.Errorf("input = %+v", in)
	}
}

func TestRefineAnalysisInputIsCapped(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	long := strings.Repeat("x", 20<<10)
	for i := 1; i <= 5; i++ {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t"})
		appliedRefinement(t, s, mustDisplayID(t, "MOD-"+string(rune('0'+i))), "**[TBD: q]**", "**q:** "+long[:290])
	}
	// Titles are the only unbounded part; make them large.
	if _, err := s.DB().Exec(`UPDATE tasks SET title = ?`, long); err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 0, 0)
	in, err := s.RefineAnalysisInput(t.Context(), a.ID, testLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Refinements) != 3 {
		t.Errorf("%d refinements fit in 64 KiB, want 3", len(in.Refinements))
	}
}

func TestCreateRefineAnalysisLimitsAndConflict(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, c := range []struct{ days, runs int }{{-1, 0}, {91, 0}, {0, -1}, {0, 501}} {
		_, err := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", c.days, c.runs)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v, want ErrInvalid", c, err)
		}
	}
	if _, err := s.CreateRefineAnalysis(t.Context(), "o", "NOPE", model.AnalysisManual, "claude", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project: err = %v", err)
	}
	if _, err := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 90, 500); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisAuto, "claude", 0, 0); !errors.Is(err, ErrConflict) {
		t.Errorf("second running: err = %v, want ErrConflict", err)
	}
}

func TestFinishRefineAnalysisStoresAndDedupes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	n, err := s.FinishRefineAnalysis(t.Context(), a.ID, 4, 9, []RefineSuggestionDraft{
		{Text: "  Do not ask about X.  ", Rationale: "asked 3 times"},
		{Text: "do not ask about x.", Rationale: "dup"},
		{Text: "   "},
		{Text: "Second"}, {Text: "Third"}, {Text: "Fourth"}, {Text: "Fifth"}, {Text: "Sixth"},
	})
	if err != nil || n != 5 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	got, err := s.GetRefineAnalysis(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AnalysisSucceeded || got.Refinements != 4 || got.Blanks != 9 || got.FinishedAt == nil || len(got.Suggestions) != 5 {
		t.Fatalf("analysis = %+v", got)
	}
	if got.Suggestions[0].Text != "Do not ask about X." || got.Suggestions[0].Status != model.SuggestionPending {
		t.Errorf("first = %+v", got.Suggestions[0])
	}
	if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, nil); !errors.Is(err, ErrConflict) {
		t.Errorf("finish twice: err = %v", err)
	}
	// An approved suggestion keeps the next analysis from proposing it again.
	if _, err := s.UpdateRefineSuggestion(t.Context(), got.Suggestions[0].ID, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionApproved)}); err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	n, err = s.FinishRefineAnalysis(t.Context(), b.ID, 0, 0, []RefineSuggestionDraft{{Text: "DO NOT ASK ABOUT X."}, {Text: "New"}})
	if err != nil || n != 1 {
		t.Errorf("n = %d, err = %v", n, err)
	}
}

func TestFinishRefineAnalysisCutsTexts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	_, err := s.FinishRefineAnalysis(t.Context(), a.ID, 1, 1, []RefineSuggestionDraft{{Text: strings.Repeat("あ", 300), Rationale: strings.Repeat("い", 500)}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRefineAnalysis(t.Context(), a.ID)
	x := got.Suggestions[0]
	if len(x.Text) > model.MaxSuggestionText || len(x.Rationale) > model.MaxSuggestionRationale || len(x.Text) < 497 {
		t.Errorf("text %d bytes, rationale %d bytes", len(x.Text), len(x.Rationale))
	}
}

func TestFailAndInterruptRefineAnalyses(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustProject(t, s, "OTH")
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	b, _ := s.CreateRefineAnalysis(t.Context(), "o", "OTH", model.AnalysisManual, "claude", 0, 0)
	if err := s.FailRefineAnalysis(t.Context(), a.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := s.FailRefineAnalysis(t.Context(), a.ID, "again"); !errors.Is(err, ErrConflict) {
		t.Errorf("fail twice: err = %v", err)
	}
	if err := s.FailRefineAnalysis(t.Context(), "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
	n, err := s.InterruptRefineAnalyses(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	got, _ := s.GetRefineAnalysis(t.Context(), b.ID)
	if got.State != model.AnalysisFailed || got.Error != "interrupted by a restart" {
		t.Errorf("analysis = %+v", got)
	}
	// A failed analysis frees the project for the next one.
	if _, err := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0); err != nil {
		t.Errorf("after fail: %v", err)
	}
}

func TestListRefineAnalysesNewestFirstWithSuggestions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	var ids []string
	for i := 0; i < model.AnalysisListLimit+2; i++ {
		a, err := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, []RefineSuggestionDraft{{Text: "s" + a.ID}}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	got, err := s.ListRefineAnalyses(t.Context(), "MOD")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != model.AnalysisListLimit || got[0].ID != ids[len(ids)-1] || len(got[0].Suggestions) != 1 {
		t.Errorf("list = %d items, first %s", len(got), got[0].ID)
	}
	if _, err := s.ListRefineAnalyses(t.Context(), "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project: err = %v", err)
	}
}

func TestUpdateRefineSuggestion(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, []RefineSuggestionDraft{{Text: "one"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRefineAnalysis(t.Context(), a.ID)
	id := got.Suggestions[0].ID

	x, err := s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionApproved), Text: ptr("  edited ")})
	if err != nil || x.Status != model.SuggestionApproved || x.Text != "edited" || x.DecidedAt == nil {
		t.Fatalf("approve: %+v, %v", x, err)
	}
	x, err = s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionRejected)})
	if err != nil || x.Status != model.SuggestionRejected || x.Text != "edited" {
		t.Fatalf("revoke: %+v, %v", x, err)
	}
	x, err = s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionPending)})
	if err != nil || x.DecidedAt != nil {
		t.Fatalf("pending: %+v, %v", x, err)
	}
	for _, in := range []model.UpdateRefineSuggestionInput{
		{Status: ptr("maybe")}, {Text: ptr("  ")}, {Text: ptr(strings.Repeat("a", 501))},
	} {
		if _, err := s.UpdateRefineSuggestion(t.Context(), id, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v, want ErrInvalid", in, err)
		}
	}
	if _, err := s.UpdateRefineSuggestion(t.Context(), "nope", model.UpdateRefineSuggestionInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
}

func TestStartRefinementCarriesApprovedLearned(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t"})
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	// Five suggestions per analysis, so two analyses carry nine 500 byte rules.
	var texts []string
	for i := 0; i < 9; i++ {
		texts = append(texts, string(rune('a'+i))+strings.Repeat("x", model.MaxSuggestionText-1))
	}
	drafts := func(ts []string) []RefineSuggestionDraft {
		var out []RefineSuggestionDraft
		for _, x := range ts {
			out = append(out, RefineSuggestionDraft{Text: x})
		}
		return out
	}
	if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, drafts(texts[:5])); err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	if _, err := s.FinishRefineAnalysis(t.Context(), b.ID, 0, 0, drafts(append(texts[5:], "pending"))); err != nil {
		t.Fatal(err)
	}
	ga, _ := s.GetRefineAnalysis(t.Context(), a.ID)
	gb, _ := s.GetRefineAnalysis(t.Context(), b.ID)
	all := append(ga.Suggestions, gb.Suggestions...)
	// All rows of an analysis share a created_at, so order them explicitly.
	for i, x := range all {
		if _, err := s.DB().Exec(`UPDATE refine_suggestions SET created_at = ? WHERE id = ?`, formatTime(time.Now().Add(time.Duration(i)*time.Second)), x.ID); err != nil {
			t.Fatal(err)
		}
		if x.Text != "pending" {
			if _, err := s.UpdateRefineSuggestion(t.Context(), x.ID, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionApproved)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, rc, err := s.StartRefinement(t.Context(), "o", mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	// Eight rules fill 4000 bytes, the ninth would pass it and is left out.
	if len(rc.Learned) != 8 || rc.Learned[0] != texts[0] || rc.Learned[7] != texts[7] {
		t.Errorf("learned has %d rules: %.20v", len(rc.Learned), rc.Learned)
	}
}

func TestRefineAnalysisDue(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	mustProject(t, s, "CCC")
	if _, err := s.UpdateProject(t.Context(), "o", "CCC", model.UpdateProjectInput{RefineAnalysisEnabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	week := time.Now().Add(-7 * 24 * time.Hour)
	due, err := s.RefineAnalysisDue(t.Context(), week)
	if err != nil || len(due) != 2 || due[0] != "AAA" || due[1] != "BBB" {
		t.Fatalf("due = %v, err = %v", due, err)
	}
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "AAA", model.AnalysisAuto, "claude", 0, 0)
	if err := s.FailRefineAnalysis(t.Context(), a.ID, "x"); err != nil {
		t.Fatal(err)
	}
	due, _ = s.RefineAnalysisDue(t.Context(), week)
	if len(due) != 1 || due[0] != "BBB" {
		t.Errorf("a failed run still counts: due = %v", due)
	}
	if _, err := s.DB().Exec(`UPDATE refine_analyses SET created_at = ?`, formatTime(week.Add(-time.Hour))); err != nil {
		t.Fatal(err)
	}
	due, _ = s.RefineAnalysisDue(t.Context(), week)
	if len(due) != 2 {
		t.Errorf("an old run does not count: due = %v", due)
	}
}

func TestProjectRefineAnalysisEnabled(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	if !p.RefineAnalysisEnabled {
		t.Error("default should be on")
	}
	p, err := s.UpdateProject(t.Context(), "o", "MOD", model.UpdateProjectInput{RefineAnalysisEnabled: ptr(false)})
	if err != nil || p.RefineAnalysisEnabled {
		t.Fatalf("off: %+v, %v", p, err)
	}
	p, err = s.UpdateProject(t.Context(), "o", "MOD", model.UpdateProjectInput{Name: ptr("renamed")})
	if err != nil || p.RefineAnalysisEnabled {
		t.Errorf("omitted must leave it off: %+v, %v", p, err)
	}
	q, err := s.CreateProject(t.Context(), "o", model.CreateProjectInput{Prefix: "NEW", Name: "n", RefineAnalysisEnabled: ptr(false)})
	if err != nil || q.RefineAnalysisEnabled {
		t.Errorf("create off: %+v, %v", q, err)
	}
}

func TestRejectReasonKeptOnlyWhileRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, []RefineSuggestionDraft{{Text: "one"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRefineAnalysis(t.Context(), a.ID)
	id := got.Suggestions[0].ID
	x, err := s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionRejected), RejectReason: ptr("  ok if scoped to docs ")})
	if err != nil || x.RejectReason != "ok if scoped to docs" {
		t.Fatalf("reject: %+v, %v", x, err)
	}
	// A reason survives an edit of the text while the status stays rejected.
	x, err = s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{Text: ptr("two")})
	if err != nil || x.RejectReason != "ok if scoped to docs" {
		t.Fatalf("edit: %+v, %v", x, err)
	}
	if _, err := s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{RejectReason: ptr(strings.Repeat("a", model.MaxRejectReason+1))}); !errors.Is(err, ErrInvalid) {
		t.Errorf("long reason: err = %v, want ErrInvalid", err)
	}
	x, err = s.UpdateRefineSuggestion(t.Context(), id, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionPending), RejectReason: ptr("ignored")})
	if err != nil || x.RejectReason != "" {
		t.Fatalf("put back: %+v, %v", x, err)
	}
}

func TestRejectedSuggestionsReachTheNextAnalysis(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, []RefineSuggestionDraft{{Text: "No reason"}, {Text: "With reason"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRefineAnalysis(t.Context(), a.ID)
	if _, err := s.UpdateRefineSuggestion(t.Context(), got.Suggestions[0].ID, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionRejected)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRefineSuggestion(t.Context(), got.Suggestions[1].ID, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionRejected), RejectReason: ptr("only for docs")}); err != nil {
		t.Fatal(err)
	}
	rej, err := s.RefineRejected(t.Context(), "MOD")
	if err != nil || len(rej) != 2 {
		t.Fatalf("rejected = %+v, %v", rej, err)
	}
	reasons := map[string]string{}
	for _, r := range rej {
		reasons[r.Text] = r.Reason
	}
	if reasons["With reason"] != "only for docs" || reasons["No reason"] != "" {
		t.Errorf("reasons = %v", reasons)
	}
	// Without a reason the same text is not proposed again, with one it may be.
	b, _ := s.CreateRefineAnalysis(t.Context(), "o", "MOD", model.AnalysisManual, "claude", 0, 0)
	n, err := s.FinishRefineAnalysis(t.Context(), b.ID, 0, 0, []RefineSuggestionDraft{{Text: "no reason"}, {Text: "With reason"}})
	if err != nil || n != 1 {
		t.Errorf("n = %d, err = %v", n, err)
	}
}
