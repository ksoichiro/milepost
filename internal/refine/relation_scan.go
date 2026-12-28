package refine

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// StartRelationScan records a running scan of the task on the default backend
// and runs it in the background. A second start while one runs is ErrConflict.
func (m *Manager) StartRelationScan(ctx context.Context, actor string, id model.DisplayID) (*model.RelationScan, error) {
	p, err := m.st.TaskProject(ctx, id)
	if err != nil {
		return nil, err
	}
	b, name, err := m.pickOn(ctx, p.ID, "", model.RunnerJobAIRelate, false)
	if err != nil {
		return nil, err
	}
	// Held across CreateRelationScan so no row is created once Close has begun.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	sc, err := m.st.CreateRelationScan(ctx, actor, id, name)
	if err != nil {
		return nil, err
	}
	w, err := m.beginWork(ctx, b, model.RunnerWorkScan, sc.ID, workState{ProjectID: p.ID, Backend: name, Task: id.String()})
	if err != nil {
		m.failRelationScan(sc.ID, asErrorOr(err, "The scan failed."))
		return nil, err
	}
	m.wg.Add(1)
	go m.runRelationScan(*sc, id, b, name, w)
	return sc, nil
}

func (m *Manager) failRelationScan(id string, e *Error) {
	msg := e.Reason
	if e.Detail != "" {
		msg += " " + truncateUTF8(e.Detail, maxDetailBytes)
	}
	if err := m.st.FailRelationScan(m.writeCtx, id, truncateUTF8(msg, maxReasonBytes+maxDetailBytes)); err != nil {
		slog.Warn("relation scan: could not record the failure", "scan", id, "err", err)
	}
}

func (m *Manager) runRelationScan(sc model.RelationScan, id model.DisplayID, b *backend, name string, w *work) {
	defer m.wg.Done()
	defer w.release()
	fail := func(reason string, err error) {
		slog.Warn("relation scan failed", "scan", sc.ID, "reason", reason, "err", err)
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		m.failRelationScan(sc.ID, &Error{Kind: model.RefineErrorOther, Reason: reason, Detail: detail})
	}
	input, err := m.st.RelationScanInput(m.writeCtx, id)
	if err != nil {
		fail("The scan could not read the project's tasks.", err)
		return
	}
	// With nothing to compare there is nothing to ask a model.
	if len(input.Others) == 0 {
		m.finishRelationScan(sc, 0, nil)
		return
	}
	rl, ok := b.runner.(Relater)
	if !ok {
		fail("The "+backendLabel(name)+" backend cannot compare tasks.", nil)
		return
	}
	p, err := m.st.TaskProject(m.writeCtx, id)
	if err != nil {
		fail("The project could not be read.", err)
		return
	}
	stored, err := m.refineModel(m.writeCtx, name)
	if err != nil {
		fail("The refine model could not be read.", err)
		return
	}
	found, err := rl.Relate(m.ctx, RelateInput{
		Language:    cmp.Or(deref(p.RefineLanguage), m.cfg.Language),
		ProjectName: p.Name,
		Model:       cmp.Or(stored, m.configModel(name)),
		Scan:        *input,
	})
	if err != nil {
		if w.parked() {
			return
		}
		if m.ctx.Err() != nil {
			m.failRelationScan(sc.ID, &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped during the scan."})
			return
		}
		m.failRelationScan(sc.ID, asErrorOr(err, "The scan failed."))
		return
	}
	drafts := make([]store.RelationCandidateDraft, len(found))
	for i, c := range found {
		drafts[i] = store.RelationCandidateDraft{Other: c.ID, Kind: c.Kind, Reason: c.Reason}
	}
	m.finishRelationScan(sc, len(input.Others), drafts)
}

func (m *Manager) finishRelationScan(sc model.RelationScan, compared int, drafts []store.RelationCandidateDraft) {
	if _, err := m.st.FinishRelationScan(m.writeCtx, sc.ID, compared, drafts); err != nil {
		slog.Error("finish relation scan", "scan", sc.ID, "err", err)
		m.failRelationScan(sc.ID, &Error{Kind: model.RefineErrorOther, Reason: "The scan result could not be saved.", Detail: err.Error()})
	}
}
