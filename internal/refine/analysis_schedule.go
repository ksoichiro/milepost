package refine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// AnalysisInterval is how long a project waits between automatic analyses.
const AnalysisInterval = 7 * 24 * time.Hour

// AnalysisStore finds the projects an automatic analysis is due on.
type AnalysisStore interface {
	RefineAnalysisDue(ctx context.Context, since time.Time) ([]string, error)
}

// AnalysisStarter starts an analysis as Manager does.
type AnalysisStarter interface {
	StartAnalysis(ctx context.Context, actor, prefix, trigger string, periodDays, maxRuns int) (*model.RefineAnalysis, error)
}

var (
	_ AnalysisStore   = (*store.Store)(nil)
	_ AnalysisStarter = (*Manager)(nil)
)

// AnalysisScheduler starts the weekly analysis. Like AutoStarter it keeps no
// state: the analysis row a start leaves is what makes the project not due, so
// a restart neither repeats nor loses a run. A failed run counts, so a broken
// backend is not retried every tick.
type AnalysisScheduler struct {
	st    AnalysisStore
	start AnalysisStarter
	now   func() time.Time
}

// NewAnalysisScheduler returns an AnalysisScheduler.
func NewAnalysisScheduler(st AnalysisStore, start AnalysisStarter, now func() time.Time) *AnalysisScheduler {
	return &AnalysisScheduler{st: st, start: start, now: now}
}

// Run ticks once now, then every interval until ctx ends.
func (a *AnalysisScheduler) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		a.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick starts an analysis on every project that is due.
func (a *AnalysisScheduler) Tick(ctx context.Context) {
	due, err := a.st.RefineAnalysisDue(ctx, a.now().Add(-AnalysisInterval))
	if err != nil {
		slog.Error("refine analysis: list due projects", "err", err)
		return
	}
	for _, prefix := range due {
		_, err := a.start.StartAnalysis(ctx, model.AnalysisAutoActor, prefix, model.AnalysisAuto, 0, 0)
		switch {
		case err == nil:
			slog.Info("refine analysis: started", "project", prefix)
		case errors.Is(err, ErrNoRunner):
			// Only this project waits, for one of its runners.
		case errors.Is(err, ErrUnavailable):
			// Nothing can start until the server is fixed; try again next tick.
			return
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// A manual run or a delete got there first.
		default:
			slog.Warn("refine analysis: could not start", "project", prefix, "err", err)
		}
	}
}
