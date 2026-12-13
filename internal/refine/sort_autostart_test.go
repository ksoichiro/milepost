package refine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

type fakeSortAutoStore struct {
	ids    []model.DisplayID
	err    error
	before time.Time
	limit  int

	retries    []store.SortRetry
	retryNow   time.Time
	retryLimit int
}

func (f *fakeSortAutoStore) SortAutoStartCandidates(_ context.Context, before time.Time, limit int) ([]model.DisplayID, error) {
	f.before, f.limit = before, limit
	return f.ids, f.err
}

func (f *fakeSortAutoStore) TakeSortSignInRetries(_ context.Context, now time.Time, limit int) ([]store.SortRetry, error) {
	f.retryNow, f.retryLimit = now, limit
	return f.retries, nil
}

type fakeSortAutoRunner struct {
	started []string
	retried []string
	errs    map[string]error
}

func (f *fakeSortAutoRunner) StartSortAuto(_ context.Context, id model.DisplayID) (*model.InboxSort, error) {
	f.started = append(f.started, id.String())
	return &model.InboxSort{}, f.errs[id.String()]
}

func (f *fakeSortAutoRunner) RetrySortAuto(_ context.Context, r store.SortRetry) (*model.InboxSort, error) {
	f.retried = append(f.retried, r.Task.String())
	return &model.InboxSort{}, f.errs[r.Task.String()]
}

func newSortAuto(st *fakeSortAutoStore, r *fakeSortAutoRunner) (*SortAutoStarter, time.Time) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	limit := func(context.Context) (int, error) { return 3, nil }
	return NewSortAutoStarter(st, r, time.Minute, limit, func() time.Time { return now }), now
}

func TestSortTickStartsCandidatesWithTheDelayAndLimit(t *testing.T) {
	st := &fakeSortAutoStore{ids: autoIDs(2), retries: []store.SortRetry{{Task: model.DisplayID{Prefix: "IN", Number: 9}}}}
	r := &fakeSortAutoRunner{}
	a, now := newSortAuto(st, r)
	a.Tick(t.Context())
	if fmt.Sprint(r.started) != "[AAA-1 AAA-2]" || fmt.Sprint(r.retried) != "[IN-9]" {
		t.Fatalf("started = %v, retried = %v", r.started, r.retried)
	}
	if !st.before.Equal(now.Add(-time.Minute)) || st.limit != 3 || st.retryLimit != 3 || !st.retryNow.Equal(now) {
		t.Errorf("before = %v, limit = %d, retry limit = %d, retry now = %v", st.before, st.limit, st.retryLimit, st.retryNow)
	}
}

func TestSortTickStopsWhenUnavailableAndSkipsRaces(t *testing.T) {
	st := &fakeSortAutoStore{ids: autoIDs(3)}
	r := &fakeSortAutoRunner{errs: map[string]error{"AAA-1": store.ErrConflict, "AAA-2": ErrUnavailable}}
	a, _ := newSortAuto(st, r)
	a.Tick(t.Context())
	if fmt.Sprint(r.started) != "[AAA-1 AAA-2]" {
		t.Fatalf("started = %v, want AAA-1 skipped over and AAA-2 to stop the tick", r.started)
	}
	r = &fakeSortAutoRunner{errs: map[string]error{"AAA-1": errors.New("boom")}}
	a, _ = newSortAuto(st, r)
	a.Tick(t.Context())
	if len(r.started) != 3 {
		t.Fatalf("started = %v, want an ordinary error not to stop the tick", r.started)
	}
}

// bothSorters is an inbox with one task and a manager with a sorting claude
// and a sorting codex, the clock fixed at the returned time.
func bothSorters(t *testing.T) (*Manager, *sortingRunner, *sortingRunner, *store.Store, model.DisplayID, time.Time) {
	t.Helper()
	s, id := inboxSetup(t)
	claude, codex := newSortingRunner(), newSortingRunner()
	m := newTestManager(t, s, claude, Config{MaxConcurrent: 2})
	m.AddBackend(model.RefineBackendCodex, codex, "/usr/bin/codex", "")
	now := time.Now()
	m.now = func() time.Time { return now }
	return m, claude, codex, s, id, now
}

func TestStartSortAutoSwitchesOnUsageLimit(t *testing.T) {
	m, claude, codex, s, id, _ := bothSorters(t)
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	claude.err = &Error{Kind: model.RefineErrorUsageLimit, Reason: "Claude usage limit reached."}
	x, err := m.StartSortAuto(t.Context(), id)
	if err != nil || x.Actor != AutoActor || x.Backend != model.RefineBackendClaude {
		t.Fatalf("StartSortAuto = %+v, %v; want an automatic sort on claude", x, err)
	}
	got := waitSort(t, s, id, model.ScanSucceeded)
	if got.ID != x.ID || got.Backend != model.RefineBackendCodex || len(codex.sorts) != 1 {
		t.Fatalf("sort = %+v; want the same sort finished on codex", got)
	}
	found := false
	for _, b := range commentBodies(t, m, id) {
		found = found || strings.Contains(b, "Codex because Claude Code hit its usage limit")
	}
	if !found {
		t.Errorf("comments = %q, want the switch noted", commentBodies(t, m, id))
	}
}

func TestStartSortAutoSkipsABackendAtItsLimit(t *testing.T) {
	m, claude, codex, s, id, _ := bothSorters(t)
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	m.lmu.Lock()
	m.limited[model.RefineBackendClaude] = m.now().Add(time.Hour)
	m.lmu.Unlock()
	x, err := m.StartSortAuto(t.Context(), id)
	if err != nil || x.Backend != model.RefineBackendCodex {
		t.Fatalf("StartSortAuto = %+v, %v; want codex", x, err)
	}
	waitSort(t, s, id, model.ScanSucceeded)
	if len(claude.sorts) != 0 || len(codex.sorts) != 1 {
		t.Errorf("claude sorted %d, codex %d; want 0 and 1", len(claude.sorts), len(codex.sorts))
	}
}

func TestStartSortAutoWaitsForTheSignInAndRetries(t *testing.T) {
	m, claude, _, s, id, now := bothSorters(t)
	claude.err = &Error{Kind: model.RefineErrorAuth, Reason: "Claude Code is not signed in."}
	x, err := m.StartSortAuto(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	failed := waitSort(t, s, id, model.ScanFailed)
	if failed.ErrorKind != string(model.RefineErrorAuth) {
		t.Fatalf("sort = %+v, want an auth failure", failed)
	}
	// The schedule is written right after the failure.
	var due []store.SortRetry
	waitFor(t, "the retry to be scheduled", func() bool {
		due, err = s.TakeSortSignInRetries(t.Context(), now.Add(store.SignInRetryInterval+time.Second), 5)
		return err == nil && len(due) == 1
	})
	claude.err = nil
	claude.out = SortOutput{Decision: model.SortStay, Reason: "unclear"}
	re, err := m.RetrySortAuto(t.Context(), due[0])
	if err != nil || re.ID != x.ID {
		t.Fatalf("RetrySortAuto = %+v, %v; want the same row reopened", re, err)
	}
	if got := waitSort(t, s, id, model.ScanSucceeded); got.ID != x.ID {
		t.Fatalf("sort = %+v, want the first row", got)
	}
}

func TestManualSortDoesNotWaitForTheSignIn(t *testing.T) {
	m, claude, _, s, id, now := bothSorters(t)
	claude.err = &Error{Kind: model.RefineErrorAuth, Reason: "Claude Code is not signed in."}
	if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	waitSort(t, s, id, model.ScanFailed)
	time.Sleep(50 * time.Millisecond)
	if due, err := s.TakeSortSignInRetries(t.Context(), now.Add(48*time.Hour), 5); err != nil || len(due) != 0 {
		t.Fatalf("due = %+v, %v; want a manual sort never retried", due, err)
	}
}
