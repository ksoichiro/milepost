package refine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ksoichiro/fuda/internal/model"
)

// StartSort records a running sort of an inbox task on the default backend
// and runs it in the background. A task outside the inbox is ErrInvalid, a
// second start while one runs ErrConflict. Manual runs, like a manual
// Refine, neither fall back to another backend nor retry a sign-in.
func (m *Manager) StartSort(ctx context.Context, actor string, id model.DisplayID) (*model.InboxSort, error) {
	b, name, err := m.pick("")
	if err != nil {
		return nil, err
	}
	// Held across CreateInboxSort so no row is created once Close has begun.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	x, err := m.st.CreateInboxSort(ctx, actor, id, name)
	if err != nil {
		return nil, err
	}
	m.wg.Add(1)
	go m.runSort(*x, b, name)
	return x, nil
}

// canRead reports whether the backend may open links: claude with read tools
// set, codex when the owner trusts its configuration (inbox design 6.1).
func (m *Manager) canRead(name string) bool {
	if name == model.RefineBackendCodex {
		return m.cfg.SortCodexRead
	}
	kept, _ := CleanReadTools(m.cfg.SortReadTools)
	return len(kept) > 0
}

func (m *Manager) failSort(id string, e *Error) {
	detail := e.Reason
	if e.Detail != "" {
		detail += " " + truncateUTF8(e.Detail, maxDetailBytes)
	}
	if err := m.st.FailInboxSort(m.writeCtx, id, e.Kind, truncateUTF8(detail, maxReasonBytes+maxDetailBytes)); err != nil {
		slog.Warn("inbox sort: could not record the failure", "sort", id, "err", err)
	}
}

// asError returns err as an *Error, worded as a failed sort when it is not one.
func asError(err error) *Error {
	var re *Error
	if !errors.As(err, &re) {
		re = &Error{Kind: model.RefineErrorOther, Reason: "The sort failed.", Detail: err.Error()}
	}
	return re
}

func (m *Manager) runSort(x model.InboxSort, b *backend, name string) {
	defer m.wg.Done()
	interrupted := &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped while sorting."}
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-m.ctx.Done():
		m.failSort(x.ID, interrupted)
		return
	}
	sorter, ok := b.runner.(Sorter)
	if !ok {
		m.failSort(x.ID, &Error{Kind: model.RefineErrorOther, Reason: "The " + backendLabel(name) + " backend cannot sort tasks."})
		return
	}
	in, err := m.st.InboxSortInput(m.writeCtx, x.ID)
	if err != nil {
		m.failSort(x.ID, &Error{Kind: model.RefineErrorOther, Reason: "The sort could not read the task.", Detail: err.Error()})
		return
	}
	stored, err := m.refineModel(m.writeCtx, name)
	if err != nil {
		m.failSort(x.ID, &Error{Kind: model.RefineErrorOther, Reason: "The refine model could not be read.", Detail: err.Error()})
		return
	}
	lang, mdl := cmp.Or(in.Language, m.cfg.Language), cmp.Or(stored, m.configModel(name))

	readState, readText := model.SortReadNone, ""
	switch {
	case !HasURL(in.Task):
	case !m.canRead(name):
		readState = model.SortReadUnavailable
	default:
		out, err := sorter.SortRead(m.ctx, SortReadInput{Language: lang, Model: mdl, Task: in.Task, Tools: m.cfg.SortReadTools})
		switch {
		case m.ctx.Err() != nil:
			m.failSort(x.ID, interrupted)
			return
		case err != nil:
			// A failed read still leaves the text to sort from.
			slog.Warn("inbox sort: the read step failed", "sort", x.ID, "err", err)
			readState = model.SortReadFailed
		case out.Opened:
			readState, readText = model.SortReadDone, out.Text
		default:
			readState, readText = model.SortReadUnread, out.Text
		}
	}

	if w := m.attachImages(&in.Task, name); w != "" {
		slog.Info("inbox sort: some images were not shown", "sort", x.ID, "note", w)
	}
	text := readText
	if readState != model.SortReadDone {
		text = ""
	}
	out, err := sorter.Sort(m.ctx, SortStepInput{Language: lang, Model: mdl, Task: in.Task, ReadState: readState, ReadText: text, Projects: in.Projects})
	if err != nil {
		if m.ctx.Err() != nil {
			m.failSort(x.ID, interrupted)
			return
		}
		m.failSort(x.ID, asError(err))
		return
	}
	if _, err := m.st.FinishInboxSort(m.writeCtx, x.ID, model.SortResult{
		ReadState: readState, ReadText: readText,
		Decision: out.Decision, Project: out.Project, Candidates: out.Candidates, Reason: out.Reason,
		Title: out.Title, Body: out.Body,
	}); err != nil {
		slog.Error("finish inbox sort", "sort", x.ID, "err", err)
		m.failSort(x.ID, &Error{Kind: model.RefineErrorOther, Reason: "The sort result could not be saved.", Detail: err.Error()})
	}
}
