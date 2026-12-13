package refine

import (
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func assertStopped(t *testing.T, s *store.Store, id model.DisplayID) {
	t.Helper()
	r := storedRefinement(t, s, id)
	if r.State != model.RefinementFailed {
		t.Errorf("state = %s, want failed", r.State)
	}
	if r.ErrorKind == nil || *r.ErrorKind != model.RefineErrorCancelled {
		t.Errorf("error kind = %v, want cancelled", r.ErrorKind)
	}
	if cm := lastComment(t, s, id); cm == nil || cm.Body != "Refine was stopped." {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerStopCancelsTheRun(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	r, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	got, err := m.Stop(t.Context(), id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.ctx.Err() == nil {
		t.Error("run context was not cancelled")
	}
	// Stop returns once the run recorded how it ended.
	if got.State != model.RefinementFailed || got.ErrorKind == nil || *got.ErrorKind != model.RefineErrorCancelled {
		t.Errorf("Stop returned %+v", got)
	}
	assertStopped(t, s, id)

	// The task is free for a new run.
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatalf("start after stop: %v", err)
	}
	f.next(t)
}

func TestManagerStopWhileQueued(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	running, queued := newTask(t, s, "MGR"), newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", running); err != nil {
		t.Fatal(err)
	}
	first := f.next(t)
	r, err := m.Start(t.Context(), "owner", queued)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Stop(t.Context(), queued, r.ID); err != nil {
		t.Fatal(err)
	}
	assertStopped(t, s, queued)
	if first.ctx.Err() != nil {
		t.Error("stopping the queued run cancelled the other one")
	}
	select {
	case <-f.calls:
		t.Error("queued run reached the runner")
	default:
	}
}

func TestManagerStopDuringBlankCheckDropsProposal(t *testing.T) {
	f := newFakeRunner()
	f.checkBlock = true
	m, s, id := checkRun(t, Config{}, f, blankBody)
	rid := storedRefinement(t, s, id).ID
	// The proposal is in, the run now waits in CheckBlanks.
	time.Sleep(50 * time.Millisecond)
	if _, err := m.Stop(t.Context(), id, rid); err != nil {
		t.Fatal(err)
	}
	assertStopped(t, s, id)
}

func TestManagerStopRefusals(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id, other := newTask(t, s, "MGR"), newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 2})

	r, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	if _, err := m.Stop(t.Context(), other, r.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("stop on another task = %v, want ErrNotFound", err)
	}
	if _, err := m.Stop(t.Context(), id, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("stop of unknown refinement = %v, want ErrNotFound", err)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if _, err := m.Stop(t.Context(), id, r.ID); !errors.Is(err, store.ErrConflict) {
		t.Errorf("stop of a finished run = %v, want ErrConflict", err)
	}
}

func TestManagerStopNotified(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})
	var fins []model.RefineFinished
	s.SetRefineNotifier(func(x model.RefineFinished) { fins = append(fins, x) })

	r, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	f.next(t)
	if _, err := m.Stop(t.Context(), id, r.ID); err != nil {
		t.Fatal(err)
	}
	// The owner stopped it, so there is nothing to tell them.
	if len(fins) != 0 {
		t.Errorf("notified %+v", fins)
	}
}
