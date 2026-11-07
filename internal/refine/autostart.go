package refine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

// AutoActor is the actor of runs the server starts on its own.
const AutoActor = model.RefineAutoActor

// AutoStore finds the tasks automatic refine is due on.
type AutoStore interface {
	RefineAutoStartCandidates(ctx context.Context, before time.Time, limit int) ([]model.DisplayID, error)
}

// AutoStartRunner starts a refinement on the backend the project chose for
// automatic refine, as Manager does.
type AutoStartRunner interface {
	StartAuto(ctx context.Context, id model.DisplayID) (*model.Refinement, error)
}

var (
	_ AutoStore       = (*store.Store)(nil)
	_ AutoStartRunner = (*Manager)(nil)
)

// AutoStarter starts refine on tasks that have not been edited for a while.
// It keeps no state: a started run leaves a refinement row, which is what
// removes the task from the candidates, so a restart can neither repeat nor
// lose a task.
type AutoStarter struct {
	st    AutoStore
	start AutoStartRunner
	delay func(context.Context) (time.Duration, error)
	limit func(context.Context) (int, error)
	now   func() time.Time
}

// NewAutoStarter returns an AutoStarter. delay and limit are read on every
// tick so a change in Preferences applies at once. limit caps the runs one
// tick starts, so enabling a project with a long backlog does not queue it all.
func NewAutoStarter(st AutoStore, start AutoStartRunner, delay func(context.Context) (time.Duration, error), limit func(context.Context) (int, error), now func() time.Time) *AutoStarter {
	return &AutoStarter{st: st, start: start, delay: delay, limit: limit, now: now}
}

// Run ticks once now, then every interval until ctx ends.
func (a *AutoStarter) Run(ctx context.Context, every time.Duration) {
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

// Tick starts a refinement on every task that is due. Runs beyond
// max_concurrent wait in the Manager like manual ones.
func (a *AutoStarter) Tick(ctx context.Context) {
	delay, err := a.delay(ctx)
	if err != nil {
		slog.Error("refine auto start: read delay", "err", err)
		return
	}
	limit, err := a.limit(ctx)
	if err != nil {
		slog.Error("refine auto start: read limit", "err", err)
		return
	}
	ids, err := a.st.RefineAutoStartCandidates(ctx, a.now().Add(-delay), limit)
	if err != nil {
		slog.Error("refine auto start: list candidates", "err", err)
		return
	}
	for _, id := range ids {
		_, err := a.start.StartAuto(ctx, id)
		switch {
		case err == nil:
			slog.Info("refine auto start: started", "task", id.String())
		case errors.Is(err, ErrUnavailable):
			// Nothing can start until the server is fixed; try again next tick.
			return
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// A manual run or a delete got there first.
		default:
			slog.Warn("refine auto start: could not start", "task", id.String(), "err", err)
		}
	}
}
