package refine

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// SetAnalysisNotifier sets the function called when an automatic analysis ends
// with at least one suggestion. Call it before StartAnalysis.
func (m *Manager) SetAnalysisNotifier(fn func(model.AnalysisFinished)) { m.analysisNotifier = fn }

// StartAnalysis records a running analysis of the project's past blanks on the
// default backend and runs it in the background. periodDays and maxRuns of zero
// mean the defaults. A second start while one runs is ErrConflict.
func (m *Manager) StartAnalysis(ctx context.Context, actor, prefix, trigger string, periodDays, maxRuns int) (*model.RefineAnalysis, error) {
	p, err := m.st.GetProject(ctx, prefix)
	if err != nil {
		return nil, err
	}
	b, name, err := m.pickOn(ctx, p.ID, "", model.RunnerJobAIAnalyze, trigger == model.AnalysisAuto)
	if err != nil {
		return nil, err
	}
	// Held across CreateRefineAnalysis so no row is created once Close has begun.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	a, err := m.st.CreateRefineAnalysis(ctx, actor, p.Prefix, trigger, name, periodDays, maxRuns)
	if err != nil {
		return nil, err
	}
	w, err := m.beginWork(ctx, b, model.RunnerWorkAnalysis, a.ID, workState{ProjectID: p.ID, Backend: name, Project: p.Prefix})
	if err != nil {
		m.failAnalysis(a.ID, asErrorOr(err, "The analysis failed."))
		return nil, err
	}
	m.wg.Add(1)
	go m.runAnalysis(*a, *p, b, name, w)
	return a, nil
}

// failAnalysis records why an analysis ended. The text is shown to the owner.
func (m *Manager) failAnalysis(id string, e *Error) {
	msg := e.Reason
	if e.Detail != "" {
		msg += " " + truncateUTF8(e.Detail, maxDetailBytes)
	}
	if err := m.st.FailRefineAnalysis(m.writeCtx, id, truncateUTF8(msg, maxReasonBytes+maxDetailBytes)); err != nil {
		slog.Warn("refine analysis: could not record the failure", "analysis", id, "err", err)
	}
}

func (m *Manager) runAnalysis(a model.RefineAnalysis, p model.Project, b *backend, name string, w *work) {
	defer m.wg.Done()
	defer w.release()
	fail := func(reason string, err error) {
		slog.Warn("refine analysis failed", "analysis", a.ID, "reason", reason, "err", err)
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		m.failAnalysis(a.ID, &Error{Kind: model.RefineErrorOther, Reason: reason, Detail: detail})
	}
	labels := func(body string) []string {
		var out []string
		for _, bl := range FindBlanks(body) {
			// Asking these is intended, so they are no sign of a missing rule.
			if !bl.DuringWork {
				out = append(out, bl.Label)
			}
		}
		return out
	}
	input, err := m.st.RefineAnalysisInput(m.writeCtx, a.ID, labels)
	if err != nil {
		fail("The analysis could not read the past refinements.", err)
		return
	}
	// With nothing to look at there is nothing to ask a model.
	if input.Blanks == 0 {
		m.finishAnalysis(a, p, 0, 0, nil)
		return
	}
	an, ok := b.runner.(Analyzer)
	if !ok {
		fail("The "+backendLabel(name)+" backend cannot analyse refine questions.", nil)
		return
	}
	stored, err := m.refineModel(m.writeCtx, name)
	if err != nil {
		fail("The refine model could not be read.", err)
		return
	}
	approved, err := m.st.RefineLearned(m.writeCtx, p.Prefix)
	if err != nil {
		fail("The approved rules could not be read.", err)
		return
	}
	rejected, err := m.st.RefineRejected(m.writeCtx, p.Prefix)
	if err != nil {
		fail("The rejected suggestions could not be read.", err)
		return
	}
	in := AnalyzeInput{
		Language:          cmp.Or(deref(p.RefineLanguage), m.cfg.Language),
		ProjectName:       p.Name,
		Model:             cmp.Or(stored, m.configModel(name)),
		OwnerInstructions: p.RefineInstructions,
		Approved:          approved,
		Rejected:          rejected,
		Refinements:       input.Refinements,
	}
	sugg, err := an.Analyze(m.ctx, in)
	if err != nil {
		if w.parked() {
			return
		}
		if m.ctx.Err() != nil {
			m.failAnalysis(a.ID, &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped during the analysis."})
			return
		}
		m.failAnalysis(a.ID, asErrorOr(err, "The analysis failed."))
		return
	}
	drafts := make([]store.RefineSuggestionDraft, len(sugg))
	for i, s := range sugg {
		drafts[i] = store.RefineSuggestionDraft{Text: s.Text, Rationale: s.Rationale}
	}
	m.finishAnalysis(a, p, len(input.Refinements), input.Blanks, drafts)
}

func (m *Manager) finishAnalysis(a model.RefineAnalysis, p model.Project, refinements, blanks int, drafts []store.RefineSuggestionDraft) {
	n, err := m.st.FinishRefineAnalysis(m.writeCtx, a.ID, refinements, blanks, drafts)
	if err != nil {
		slog.Error("finish refine analysis", "analysis", a.ID, "err", err)
		m.failAnalysis(a.ID, &Error{Kind: model.RefineErrorOther, Reason: "The analysis result could not be saved.", Detail: err.Error()})
		return
	}
	if a.Trigger == model.AnalysisAuto && n > 0 && m.analysisNotifier != nil {
		m.analysisNotifier(model.AnalysisFinished{AnalysisID: a.ID, ProjectPrefix: p.Prefix, Suggestions: n})
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
