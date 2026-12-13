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

type fakeDueStore struct {
	due   []string
	err   error
	since time.Time
}

func (f *fakeDueStore) RefineAnalysisDue(_ context.Context, since time.Time) ([]string, error) {
	f.since = since
	return f.due, f.err
}

type startedAnalysis struct {
	actor, prefix, trigger string
	days, runs             int
}

type fakeAnalysisStarter struct {
	mu      sync.Mutex
	started []startedAnalysis
	errs    map[string]error
}

func (f *fakeAnalysisStarter) StartAnalysis(_ context.Context, actor, prefix, trigger string, days, runs int) (*model.RefineAnalysis, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, startedAnalysis{actor, prefix, trigger, days, runs})
	return &model.RefineAnalysis{}, f.errs[prefix]
}

func TestAnalysisSchedulerStartsDueProjectsWithDefaults(t *testing.T) {
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	st := &fakeDueStore{due: []string{"AAA", "BBB"}}
	r := &fakeAnalysisStarter{}
	NewAnalysisScheduler(st, r, func() time.Time { return now }).Tick(t.Context())
	if want := now.Add(-7 * 24 * time.Hour); !st.since.Equal(want) {
		t.Errorf("due since %v, want %v", st.since, want)
	}
	want := []startedAnalysis{
		{model.AnalysisAutoActor, "AAA", model.AnalysisAuto, 0, 0},
		{model.AnalysisAutoActor, "BBB", model.AnalysisAuto, 0, 0},
	}
	if len(r.started) != 2 || r.started[0] != want[0] || r.started[1] != want[1] {
		t.Errorf("started = %v", r.started)
	}
}

func TestAnalysisSchedulerNothingDue(t *testing.T) {
	r := &fakeAnalysisStarter{}
	NewAnalysisScheduler(&fakeDueStore{}, r, time.Now).Tick(t.Context())
	if len(r.started) != 0 {
		t.Errorf("started = %v", r.started)
	}
}

func TestAnalysisSchedulerErrors(t *testing.T) {
	t.Run("store error starts nothing", func(t *testing.T) {
		r := &fakeAnalysisStarter{}
		NewAnalysisScheduler(&fakeDueStore{due: []string{"AAA"}, err: errors.New("boom")}, r, time.Now).Tick(t.Context())
		if len(r.started) != 0 {
			t.Errorf("started = %v", r.started)
		}
	})
	t.Run("unavailable stops the tick", func(t *testing.T) {
		r := &fakeAnalysisStarter{errs: map[string]error{"AAA": ErrUnavailable}}
		NewAnalysisScheduler(&fakeDueStore{due: []string{"AAA", "BBB"}}, r, time.Now).Tick(t.Context())
		if len(r.started) != 1 {
			t.Errorf("started = %v", r.started)
		}
	})
	t.Run("conflict and other errors go on to the next", func(t *testing.T) {
		r := &fakeAnalysisStarter{errs: map[string]error{"AAA": store.ErrConflict, "BBB": errors.New("x")}}
		NewAnalysisScheduler(&fakeDueStore{due: []string{"AAA", "BBB", "CCC"}}, r, time.Now).Tick(t.Context())
		if len(r.started) != 3 {
			t.Errorf("started = %v", r.started)
		}
	})
}

// With the real store a failed run keeps the project from being due for a week
// and a restart (a new scheduler) neither repeats nor loses a run.
func TestAnalysisSchedulerWithStoreIsStateless(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	r := newAnalyzingRunner()
	r.err = &Error{Kind: model.RefineErrorOther, Reason: "x"}
	m := newTestManager(t, s, r, Config{})
	NewAnalysisScheduler(s, m, time.Now).Tick(t.Context())
	list, _ := s.ListRefineAnalyses(t.Context(), "AAA")
	if len(list) != 1 || list[0].Trigger != model.AnalysisAuto || list[0].Actor != model.AnalysisAutoActor {
		t.Fatalf("list = %+v", list)
	}
	waitAnalysis(t, s, list[0].ID, model.AnalysisFailed)
	NewAnalysisScheduler(s, m, time.Now).Tick(t.Context())
	if list, _ = s.ListRefineAnalyses(t.Context(), "AAA"); len(list) != 1 {
		t.Errorf("a failed run must count: %d analyses", len(list))
	}
	// A week later it is due again.
	NewAnalysisScheduler(s, m, func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }).Tick(t.Context())
	if list, _ = s.ListRefineAnalyses(t.Context(), "AAA"); len(list) != 2 {
		t.Errorf("after a week: %d analyses", len(list))
	}
}
