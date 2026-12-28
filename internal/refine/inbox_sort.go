package refine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// StartSort records a running sort of an inbox task on the default backend
// and runs it in the background. A task outside the inbox is ErrInvalid, a
// second start while one runs ErrConflict. Manual runs, like a manual
// Refine, neither fall back to another backend nor retry a sign-in.
func (m *Manager) StartSort(ctx context.Context, actor string, id model.DisplayID) (*model.InboxSort, error) {
	b, name, err := m.pickOn(ctx, "", "", model.RunnerJobAISort, false)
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
	if err := m.launchSort(ctx, *x, b, name, nil); err != nil {
		return nil, err
	}
	return x, nil
}

// StartSortAuto starts a sort for automatic sorting, on the backend chain
// automatic Refine uses (the inbox's auto backend, then the fallbacks), so a
// backend at its usage limit is skipped and a run that hits it moves on.
func (m *Manager) StartSortAuto(ctx context.Context, id model.DisplayID) (*model.InboxSort, error) {
	p, err := m.st.TaskProject(ctx, id)
	if err != nil {
		return nil, err
	}
	b, name, rest, skipped, err := m.pickAuto(ctx, "", model.RunnerJobAISort, p.RefineAutoBackend)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	x, err := m.st.CreateInboxSort(ctx, AutoActor, id, name)
	if err != nil {
		return nil, err
	}
	if skipped != "" {
		m.noteSwitch(model.RefineContext{DisplayID: id.String(), RefinementID: x.ID}, skipped, name, model.RefineErrorUsageLimit)
	}
	if err := m.launchSort(ctx, *x, b, name, rest); err != nil {
		return nil, err
	}
	return x, nil
}

// RetrySortAuto reopens an automatic sort that failed for want of a sign-in,
// on the backend that run used and with no fallback left to switch to.
// ErrConflict means the retry is no longer wanted.
func (m *Manager) RetrySortAuto(ctx context.Context, retry store.SortRetry) (*model.InboxSort, error) {
	b, name, err := m.pickOn(ctx, "", retry.Backend, model.RunnerJobAISort, false)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	x, err := m.st.StartSortSignInRetry(ctx, retry)
	if err != nil {
		return nil, err
	}
	// An empty rest that is not nil marks the run as automatic.
	if err := m.launchSort(ctx, *x, b, name, []string{}); err != nil {
		return nil, err
	}
	return x, nil
}

// launchSort runs a sort whose row was just created or reopened. Call it with
// mu held.
func (m *Manager) launchSort(ctx context.Context, x model.InboxSort, b *backend, name string, rest []string) error {
	// A retry reopens the same sort, whose earlier jobs must not answer it.
	w, err := m.beginWork(ctx, b, model.RunnerWorkSort, x.ID, workState{Round: ulid.Make().String(), Backend: name, Rest: rest})
	if err != nil {
		m.failSort(x.ID, asErrorOr(err, "The sort failed."))
		return err
	}
	m.wg.Add(1)
	go m.runSort(x, b, name, rest, w)
	return nil
}

// switchSortOnLimit is switchOnLimit for a sort: an automatic sort whose
// backend is at the usage limit or signed out moves to the next free backend
// of rest. ok is false for any other error, for a manual sort (rest is nil)
// and when nothing is left.
func (m *Manager) switchSortOnLimit(x model.InboxSort, w *work, displayID, name string, rest []string, re *Error) (next string, nb *backend, left []string, ok bool) {
	if (re.Kind != model.RefineErrorUsageLimit && re.Kind != model.RefineErrorAuth) || rest == nil {
		return "", nil, nil, false
	}
	if re.Kind == model.RefineErrorUsageLimit {
		m.lmu.Lock()
		m.limited[limitedOn(w.runner(), name)] = m.now().Add(usageLimitCooldown)
		m.lmu.Unlock()
	}
	for i, n := range rest {
		cb, err := m.pickNext(m.writeCtx, w, model.RunnerJobAISort, n)
		if err != nil {
			continue
		}
		if limited, err := m.atLimit(m.writeCtx, cb.runnerID, n); err != nil || limited {
			continue
		}
		if err := w.switchTo(m.writeCtx, n, rest[i+1:], re.Kind); err != nil {
			slog.Warn("inbox sort auto switch: could not save the next step", "sort", x.ID, "err", err)
			return "", nil, nil, false
		}
		if err := m.st.SwitchInboxSortBackend(m.writeCtx, x.ID, n); err != nil {
			slog.Warn("inbox sort auto switch: could not move the sort", "sort", x.ID, "err", err)
			return "", nil, nil, false
		}
		m.noteSwitch(model.RefineContext{DisplayID: displayID, RefinementID: x.ID}, name, n, re.Kind)
		return n, cb, rest[i+1:], true
	}
	return "", nil, nil, false
}

// canRead reports whether the backend may open links: claude with read tools
// set, codex when the owner trusts its configuration (inbox design 6.1).
func (m *Manager) canRead(name string) bool {
	return canReadLinks(name, m.cfg.SortReadTools, m.cfg.SortCodexRead)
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

// asErrorOr returns err as an *Error, with the reason given when it is not one.
func asErrorOr(err error, reason string) *Error {
	var re *Error
	if !errors.As(err, &re) {
		re = &Error{Kind: model.RefineErrorOther, Reason: reason, Detail: err.Error()}
	}
	return re
}

// runSort executes one sort. rest is what an automatic sort falls back to when
// its backend is at the usage limit or signed out; nil marks a manual sort,
// which does neither that nor wait for a sign-in.
func (m *Manager) runSort(x model.InboxSort, b *backend, name string, rest []string, w *work) {
	defer m.wg.Done()
	defer w.release()
	interrupted := &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped while sorting."}
	if w == nil {
		select {
		case m.sem <- struct{}{}:
			defer func() { <-m.sem }()
		case <-m.ctx.Done():
			m.failSort(x.ID, interrupted)
			return
		}
	}
	in, err := m.st.InboxSortInput(m.writeCtx, x.ID)
	if err != nil {
		m.failSort(x.ID, &Error{Kind: model.RefineErrorOther, Reason: "The sort could not read the task.", Detail: err.Error()})
		return
	}
	for {
		re, readState, readText, out := m.sortOnce(x, b, name, in, w)
		if re != nil && w.parked() {
			return
		}
		if re == nil {
			if _, err := m.st.FinishInboxSort(m.writeCtx, x.ID, model.SortResult{
				ReadState: readState, ReadText: readText,
				Decision: out.Decision, Project: out.Project, Candidates: out.Candidates, Reason: out.Reason,
				Title: out.Title, Body: out.Body,
			}); err != nil {
				slog.Error("finish inbox sort", "sort", x.ID, "err", err)
				m.failSort(x.ID, &Error{Kind: model.RefineErrorOther, Reason: "The sort result could not be saved.", Detail: err.Error()})
			}
			return
		}
		if re.Kind != model.RefineErrorInterrupted {
			if next, nextB, left, ok := m.switchSortOnLimit(x, w, in.Task.DisplayID, name, rest, re); ok {
				b, name, rest = nextB, next, left
				continue
			}
		}
		m.failSort(x.ID, re)
		// A sort that no backend could run for want of a sign-in is tried again
		// later, as Refine does (see the sign-in retry design).
		if re.Kind == model.RefineErrorAuth && rest != nil {
			if err := m.st.ScheduleSortSignInRetry(m.writeCtx, x.ID, m.now()); err != nil {
				slog.Warn("inbox sort sign-in retry: could not schedule", "sort", x.ID, "err", err)
			}
		}
		return
	}
}

// sortOnce runs the read step and the sort step on one backend. It returns an
// error to record when the sort cannot finish, else the read step's outcome
// and the sort's output.
func (m *Manager) sortOnce(x model.InboxSort, b *backend, name string, in *model.SortInput, w *work) (re *Error, readState string, readText string, out SortOutput) {
	interrupted := &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped while sorting."}
	sorter, ok := b.runner.(Sorter)
	if !ok {
		return &Error{Kind: model.RefineErrorOther, Reason: "The " + backendLabel(name) + " backend cannot sort tasks."}, "", "", out
	}
	stored, err := m.refineModel(m.writeCtx, name)
	if err != nil {
		return &Error{Kind: model.RefineErrorOther, Reason: "The refine model could not be read.", Detail: err.Error()}, "", "", out
	}
	lang, mdl := cmp.Or(in.Language, m.cfg.Language), cmp.Or(stored, m.configModel(name))

	task := in.Task
	readState = model.SortReadNone
	switch {
	case !HasURL(task):
	case w == nil && !m.canRead(name):
		readState = model.SortReadUnavailable
	default:
		r, err := sorter.SortRead(m.ctx, SortReadInput{Language: lang, Model: mdl, Task: task, Tools: m.cfg.SortReadTools})
		switch {
		case m.ctx.Err() != nil:
			return interrupted, "", "", out
		case w.isCanceled():
			return asErrorOr(err, "The sort failed."), "", "", out
		case errors.Is(err, errReadUnavailable):
			readState = model.SortReadUnavailable
		case err != nil:
			// A failed read still leaves the text to sort from.
			slog.Warn("inbox sort: the read step failed", "sort", x.ID, "err", err)
			readState = model.SortReadFailed
		case r.Opened:
			readState, readText = model.SortReadDone, r.Text
		default:
			readState, readText = model.SortReadUnread, r.Text
		}
	}

	task.Attached = nil
	if w := m.attachImages(&task, name); w != "" {
		slog.Info("inbox sort: some images were not shown", "sort", x.ID, "note", w)
	}
	text := readText
	if readState != model.SortReadDone {
		text = ""
	}
	out, err = sorter.Sort(m.ctx, SortStepInput{Language: lang, Model: mdl, Task: task, ReadState: readState, ReadText: text, Projects: in.Projects})
	if err != nil {
		if m.ctx.Err() != nil {
			return interrupted, "", "", out
		}
		return asErrorOr(err, "The sort failed."), "", "", out
	}
	return nil, readState, readText, out
}
