package refine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// SortAutoStore finds the inbox tasks automatic sorting is due on.
type SortAutoStore interface {
	SortAutoStartCandidates(ctx context.Context, before time.Time, limit int) ([]model.DisplayID, error)
	// TakeSortSignInRetries returns the failed sorts that wait for a sign-in
	// and are due.
	TakeSortSignInRetries(ctx context.Context, now time.Time, limit int) ([]store.SortRetry, error)
}

// SortAutoRunner starts a sort the way Manager does for automatic sorting.
type SortAutoRunner interface {
	StartSortAuto(ctx context.Context, id model.DisplayID) (*model.InboxSort, error)
	RetrySortAuto(ctx context.Context, retry store.SortRetry) (*model.InboxSort, error)
}

var (
	_ SortAutoStore  = (*store.Store)(nil)
	_ SortAutoRunner = (*Manager)(nil)
)

// SortAutoStarter sorts inbox tasks that have not been edited for a while
// (inbox design 5.4). It runs on the same 30 second tick and the same
// per-tick limit as AutoStarter but counts its own runs, so a burst of Refine
// runs never pushes sorts out of a tick. It keeps no state: a started sort
// leaves a row, which is what removes the task from the candidates.
type SortAutoStarter struct {
	st    SortAutoStore
	start SortAutoRunner
	delay time.Duration
	limit func(context.Context) (int, error)
	now   func() time.Time
}

// NewSortAutoStarter returns a SortAutoStarter. delay is [sort] delay, fixed at
// startup. limit is read on every tick.
func NewSortAutoStarter(st SortAutoStore, start SortAutoRunner, delay time.Duration, limit func(context.Context) (int, error), now func() time.Time) *SortAutoStarter {
	return &SortAutoStarter{st: st, start: start, delay: delay, limit: limit, now: now}
}

// Run ticks once now, then every interval until ctx ends.
func (a *SortAutoStarter) Run(ctx context.Context, every time.Duration) {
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

// Tick starts a sort on every task that is due, then retries the sorts that
// were waiting for a sign-in.
func (a *SortAutoStarter) Tick(ctx context.Context) {
	limit, err := a.limit(ctx)
	if err != nil {
		slog.Error("inbox auto sort: read limit", "err", err)
		return
	}
	a.startDue(ctx, limit)
	a.retrySignIn(ctx, limit)
}

func (a *SortAutoStarter) startDue(ctx context.Context, limit int) {
	ids, err := a.st.SortAutoStartCandidates(ctx, a.now().Add(-a.delay), limit)
	if err != nil {
		slog.Error("inbox auto sort: list candidates", "err", err)
		return
	}
	for _, id := range ids {
		_, err := a.start.StartSortAuto(ctx, id)
		switch {
		case err == nil:
			slog.Info("inbox auto sort: started", "task", id.String())
		case errors.Is(err, ErrNoRunner):
			// Only this project waits, for one of its runners.
		case errors.Is(err, ErrUnavailable):
			// Nothing can start until the server is fixed; try again next tick.
			return
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// A manual sort or a delete got there first.
		default:
			slog.Warn("inbox auto sort: could not start", "task", id.String(), "err", err)
		}
	}
}

func (a *SortAutoStarter) retrySignIn(ctx context.Context, limit int) {
	due, err := a.st.TakeSortSignInRetries(ctx, a.now(), limit)
	if err != nil {
		slog.Error("inbox sort sign-in retry: list due sorts", "err", err)
		return
	}
	for _, r := range due {
		_, err := a.start.RetrySortAuto(ctx, r)
		switch {
		case err == nil:
			slog.Info("inbox sort sign-in retry: started", "task", r.Task.String())
		case errors.Is(err, ErrNoRunner):
			// Only this project waits, for one of its runners.
		case errors.Is(err, ErrUnavailable):
			return
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// The owner started a sort or the task is gone.
		default:
			slog.Warn("inbox sort sign-in retry: could not start", "task", r.Task.String(), "err", err)
		}
	}
}
