package refine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

type fakeAutoStore struct {
	ids    []model.DisplayID
	err    error
	before time.Time
	limit  int

	retries    []store.SignInRetry
	retryErr   error
	retryNow   time.Time
	retryLimit int
}

func (f *fakeAutoStore) RefineAutoStartCandidates(_ context.Context, before time.Time, limit int) ([]model.DisplayID, error) {
	f.before = before
	f.limit = limit
	return f.ids, f.err
}

func (f *fakeAutoStore) TakeSignInRetries(_ context.Context, now time.Time, limit int) ([]store.SignInRetry, error) {
	f.retryNow, f.retryLimit = now, limit
	return f.retries, f.retryErr
}

type fakeAutoRunner struct {
	mu      sync.Mutex
	started []string
	retried []string
	errs    map[string]error
}

func (f *fakeAutoRunner) StartAuto(_ context.Context, id model.DisplayID) (*model.Refinement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, AutoActor+" "+id.String())
	return &model.Refinement{}, f.errs[id.String()]
}

func (f *fakeAutoRunner) RetryAuto(_ context.Context, r store.SignInRetry) (*model.Refinement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retried = append(f.retried, r.Task.String())
	return &model.Refinement{}, f.errs[r.Task.String()]
}

func autoIDs(n int) []model.DisplayID {
	out := make([]model.DisplayID, n)
	for i := range out {
		out[i] = model.DisplayID{Prefix: "AAA", Number: int64(i + 1)}
	}
	return out
}

func newAuto(st *fakeAutoStore, r *fakeAutoRunner) (*AutoStarter, time.Time) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	delay := func(context.Context) (time.Duration, error) { return 5 * time.Minute, nil }
	limit := func(context.Context) (int, error) { return 3, nil }
	return NewAutoStarter(st, r, delay, limit, func() time.Time { return now }), now
}

func TestTickStartsCandidatesWithActor(t *testing.T) {
	st := &fakeAutoStore{ids: autoIDs(2)}
	r := &fakeAutoRunner{}
	a, now := newAuto(st, r)
	a.Tick(t.Context())
	if want := []string{"milepost-auto-refine AAA-1", "milepost-auto-refine AAA-2"}; fmt.Sprint(r.started) != fmt.Sprint(want) {
		t.Fatalf("started = %v, want %v", r.started, want)
	}
	if want := now.Add(-5 * time.Minute); !st.before.Equal(want) {
		t.Fatalf("before = %v, want %v", st.before, want)
	}
	if st.limit != 3 {
		t.Fatalf("limit = %d, want 3", st.limit)
	}
}

func TestTickSkipsConflictAndNotFound(t *testing.T) {
	st := &fakeAutoStore{ids: autoIDs(3)}
	r := &fakeAutoRunner{errs: map[string]error{
		"AAA-1": fmt.Errorf("%w: already running", store.ErrConflict),
		"AAA-2": store.ErrNotFound,
	}}
	a, _ := newAuto(st, r)
	a.Tick(t.Context())
	if len(r.started) != 3 {
		t.Fatalf("started = %v, want all three tried", r.started)
	}
}

func TestTickLogsOtherErrorsAndContinues(t *testing.T) {
	st := &fakeAutoStore{ids: autoIDs(2)}
	r := &fakeAutoRunner{errs: map[string]error{"AAA-1": fmt.Errorf("%w: repo_path gone", store.ErrInvalid)}}
	a, _ := newAuto(st, r)
	a.Tick(t.Context())
	if len(r.started) != 2 {
		t.Fatalf("started = %v, want the second task still tried", r.started)
	}
}

func TestTickStopsOnUnavailable(t *testing.T) {
	st := &fakeAutoStore{ids: autoIDs(3)}
	r := &fakeAutoRunner{errs: map[string]error{"AAA-1": fmt.Errorf("%w: no claude", ErrUnavailable)}}
	a, _ := newAuto(st, r)
	a.Tick(t.Context())
	if len(r.started) != 1 {
		t.Fatalf("started = %v, want only the first attempt", r.started)
	}
}

func TestTickStoreErrorStartsNothing(t *testing.T) {
	st := &fakeAutoStore{ids: autoIDs(1), err: errors.New("db down")}
	r := &fakeAutoRunner{}
	a, _ := newAuto(st, r)
	a.Tick(t.Context())
	if len(r.started) != 0 {
		t.Fatalf("started = %v, want none", r.started)
	}
}

func TestRunStopsOnContextDone(t *testing.T) {
	st := &fakeAutoStore{ids: autoIDs(1)}
	r := &fakeAutoRunner{}
	a, _ := newAuto(st, r)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { a.Run(ctx, time.Hour); close(done) }()
	// The first tick runs at once, before any interval has passed.
	deadline := time.After(5 * time.Second)
	for {
		r.mu.Lock()
		n := len(r.started)
		r.mu.Unlock()
		if n > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("no tick at start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestTickRetriesSignInRunsWithTheTickTime(t *testing.T) {
	st := &fakeAutoStore{retries: []store.SignInRetry{{Task: autoIDs(2)[0]}, {Task: autoIDs(2)[1]}}}
	r := &fakeAutoRunner{}
	a, now := newAuto(st, r)
	a.Tick(t.Context())
	if want := []string{"AAA-1", "AAA-2"}; fmt.Sprint(r.retried) != fmt.Sprint(want) {
		t.Fatalf("retried = %v, want %v", r.retried, want)
	}
	if !st.retryNow.Equal(now) || st.retryLimit != 3 {
		t.Errorf("took retries at %v with limit %d, want %v and 3", st.retryNow, st.retryLimit, now)
	}
}

func TestTickRetryLetsConflictsGoAndStopsOnUnavailable(t *testing.T) {
	st := &fakeAutoStore{retries: []store.SignInRetry{{Task: autoIDs(3)[0]}, {Task: autoIDs(3)[1]}, {Task: autoIDs(3)[2]}}}
	r := &fakeAutoRunner{errs: map[string]error{
		"AAA-1": fmt.Errorf("%w: owner got there first", store.ErrConflict),
		"AAA-2": fmt.Errorf("%w: no claude", ErrUnavailable),
	}}
	a, _ := newAuto(st, r)
	a.Tick(t.Context())
	if want := []string{"AAA-1", "AAA-2"}; fmt.Sprint(r.retried) != fmt.Sprint(want) {
		t.Fatalf("retried = %v, want the third left for the next tick", r.retried)
	}
}

func TestTickRetryStoreErrorRetriesNothing(t *testing.T) {
	st := &fakeAutoStore{retryErr: errors.New("db down")}
	r := &fakeAutoRunner{}
	a, _ := newAuto(st, r)
	a.Tick(t.Context())
	if len(r.retried) != 0 {
		t.Fatalf("retried = %v, want none", r.retried)
	}
}
