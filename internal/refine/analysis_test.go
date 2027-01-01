package refine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// analyzingRunner is a fakeRunner that can also analyse.
type analyzingRunner struct {
	*fakeRunner
	sugg  []Suggestion
	err   error
	block bool
	seen  chan AnalyzeInput
}

func newAnalyzingRunner() *analyzingRunner {
	return &analyzingRunner{fakeRunner: newFakeRunner(), seen: make(chan AnalyzeInput, 4)}
}

func (a *analyzingRunner) Analyze(ctx context.Context, in AnalyzeInput) ([]Suggestion, error) {
	a.seen <- in
	if a.block {
		<-ctx.Done()
		return nil, &Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
	return a.sugg, a.err
}

// manualApplied leaves one applied refinement with a blank on a new task of a
// project that does not auto-apply.
func manualApplied(t *testing.T, s *store.Store, prefix string) {
	t.Helper()
	newProject(t, s, prefix, model.CreateProjectInput{RefineAutoApply: ptr(false)})
	id := newTask(t, s, prefix)
	_, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), rc.RefinementID, "T", "**[TBD: which port]**\n**[Ask during work: which layout]**", nil, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyRefinement(t.Context(), "owner", id, rc.RefinementID); err != nil {
		t.Fatal(err)
	}
}

func waitAnalysis(t *testing.T, s *store.Store, id string, want string) *model.RefineAnalysis {
	t.Helper()
	var a *model.RefineAnalysis
	waitFor(t, "analysis "+want, func() bool {
		var err error
		if a, err = s.GetRefineAnalysis(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		return a.State == want
	})
	return a
}

func TestStartAnalysisStoresSuggestions(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	r.sugg = []Suggestion{{Text: "Do not ask about ports.", Rationale: "once"}, {Text: "  "}}
	m := newTestManager(t, s, r, Config{Language: "Japanese", Model: "sonnet"})
	var notified []model.AnalysisFinished
	var mu sync.Mutex
	m.SetAnalysisNotifier(func(f model.AnalysisFinished) { mu.Lock(); notified = append(notified, f); mu.Unlock() })

	a, err := m.StartAnalysis(t.Context(), "owner", "AAA", model.AnalysisManual, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.State != model.AnalysisRunning || a.Backend != model.RefineBackendClaude || a.Trigger != model.AnalysisManual {
		t.Errorf("started = %+v", a)
	}
	got := waitAnalysis(t, s, a.ID, model.AnalysisSucceeded)
	if got.Refinements != 1 || got.Blanks != 1 || len(got.Suggestions) != 1 || got.Suggestions[0].Status != model.SuggestionPending {
		t.Errorf("analysis = %+v", got)
	}
	in := <-r.seen
	if in.Language != "Japanese" || in.Model != "sonnet" || in.ProjectName != "AAA project" || len(in.Refinements) != 1 ||
		in.Refinements[0].Blanks[0].Label != "which port" || in.Refinements[0].Blanks[0].Fate != model.BlankOpen {
		t.Errorf("analyze input = %+v", in)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notified) != 0 {
		t.Errorf("a manual run must not notify: %v", notified)
	}
}

func TestStartAnalysisAutoNotifiesOnSuggestions(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	r.sugg = []Suggestion{{Text: "Rule.", Rationale: "r"}}
	m := newTestManager(t, s, r, Config{})
	got := make(chan model.AnalysisFinished, 2)
	m.SetAnalysisNotifier(func(f model.AnalysisFinished) { got <- f })
	a, err := m.StartAnalysis(t.Context(), model.AnalysisAutoActor, "AAA", model.AnalysisAuto, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, s, a.ID, model.AnalysisSucceeded)
	select {
	case f := <-got:
		if f.AnalysisID != a.ID || f.ProjectPrefix != "AAA" || f.Suggestions != 1 {
			t.Errorf("notified = %+v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
	}
}

func TestStartAnalysisAutoWithoutSuggestionsDoesNotNotify(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	m := newTestManager(t, s, r, Config{})
	called := make(chan struct{}, 1)
	m.SetAnalysisNotifier(func(model.AnalysisFinished) { called <- struct{}{} })
	a, _ := m.StartAnalysis(t.Context(), model.AnalysisAutoActor, "AAA", model.AnalysisAuto, 0, 0)
	waitAnalysis(t, s, a.ID, model.AnalysisSucceeded)
	select {
	case <-called:
		t.Error("notified without suggestions")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestStartAnalysisNoBlanksSkipsTheModel(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	r := newAnalyzingRunner()
	m := newTestManager(t, s, r, Config{})
	a, err := m.StartAnalysis(t.Context(), "owner", "AAA", model.AnalysisManual, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := waitAnalysis(t, s, a.ID, model.AnalysisSucceeded)
	if got.Blanks != 0 || len(got.Suggestions) != 0 {
		t.Errorf("analysis = %+v", got)
	}
	select {
	case <-r.seen:
		t.Error("the model was called with nothing to analyse")
	default:
	}
}

func TestStartAnalysisRunnerError(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	r.err = &Error{Kind: model.RefineErrorAuth, Reason: "Claude Code is not signed in."}
	m := newTestManager(t, s, r, Config{})
	a, _ := m.StartAnalysis(t.Context(), "owner", "AAA", model.AnalysisManual, 0, 0)
	got := waitAnalysis(t, s, a.ID, model.AnalysisFailed)
	if got.Error != "Claude Code is not signed in." || got.FinishedAt == nil {
		t.Errorf("analysis = %+v", got)
	}
}

func TestStartAnalysisWithoutAnalyzerFails(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	m := newTestManager(t, s, newFakeRunner(), Config{})
	a, _ := m.StartAnalysis(t.Context(), "owner", "AAA", model.AnalysisManual, 0, 0)
	got := waitAnalysis(t, s, a.ID, model.AnalysisFailed)
	if got.Error == "" {
		t.Error("a backend that cannot analyse must say so")
	}
}

func TestStartAnalysisConflictAndInvalid(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	r.block = true
	m := newTestManager(t, s, r, Config{})
	if _, err := m.StartAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, 0, 1000); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("max_runs 1000: err = %v", err)
	}
	if _, err := m.StartAnalysis(t.Context(), "o", "NOPE", model.AnalysisManual, 0, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown project: err = %v", err)
	}
	if _, err := m.StartAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, 0, 0); err != nil {
		t.Fatal(err)
	}
	<-r.seen
	if _, err := m.StartAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, 0, 0); !errors.Is(err, store.ErrConflict) {
		t.Errorf("second start: err = %v, want ErrConflict", err)
	}
}

func TestStartAnalysisUnavailable(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	m := NewManager(s, newAnalyzingRunner(), Config{}, "claude was not found")
	t.Cleanup(m.Close)
	if _, err := m.StartAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, 0, 0); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

func TestCloseInterruptsAnalysisAndRecoverMarksLeftovers(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	r.block = true
	m := newTestManager(t, s, r, Config{})
	a, _ := m.StartAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, 0, 0)
	<-r.seen
	m.Close()
	got, _ := s.GetRefineAnalysis(t.Context(), a.ID)
	if got.State != model.AnalysisFailed {
		t.Errorf("state after Close = %s", got.State)
	}

	// A row left running by a process that died is failed by Recover.
	b, err := s.CreateRefineAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, "claude", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	m2 := newTestManager(t, s, newAnalyzingRunner(), Config{})
	if err := m2.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetRefineAnalysis(t.Context(), b.ID)
	if got.State != model.AnalysisFailed || got.Error != "interrupted by a restart" {
		t.Errorf("after Recover = %+v", got)
	}
}

func TestStartAnalysisPassesOwnerAndApprovedRules(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	if _, err := s.UpdateProject(t.Context(), "o", "AAA", model.UpdateProjectInput{RefineInstructions: ptr("Owner text.")}); err != nil {
		t.Fatal(err)
	}
	first, _ := s.CreateRefineAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, "claude", 0, 0)
	if _, err := s.FinishRefineAnalysis(t.Context(), first.ID, 0, 0, []store.RefineSuggestionDraft{{Text: "Old rule."}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRefineAnalysis(t.Context(), first.ID)
	if _, err := s.UpdateRefineSuggestion(t.Context(), got.Suggestions[0].ID, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionApproved)}); err != nil {
		t.Fatal(err)
	}
	r := newAnalyzingRunner()
	r.sugg = []Suggestion{{Text: "old rule."}, {Text: "New rule."}}
	m := newTestManager(t, s, r, Config{})
	a, _ := m.StartAnalysis(t.Context(), "o", "AAA", model.AnalysisManual, 0, 0)
	in := <-r.seen
	if in.OwnerInstructions != "Owner text." || len(in.Approved) != 1 || in.Approved[0] != "Old rule." {
		t.Errorf("input = %+v", in)
	}
	done := waitAnalysis(t, s, a.ID, model.AnalysisSucceeded)
	if len(done.Suggestions) != 1 || done.Suggestions[0].Text != "New rule." {
		t.Errorf("an approved rule must not be proposed again: %+v", done.Suggestions)
	}
}
