package refine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// AutoActor is the actor of runs the server starts on its own.
const AutoActor = model.RefineAutoActor

// AutoStore finds the tasks automatic refine is due on.
type AutoStore interface {
	RefineAutoStartCandidates(ctx context.Context, before time.Time, limit int) ([]model.DisplayID, error)
	// TakeSignInRetries returns the failed runs that wait for a sign-in and are
	// due, and stops the ones that have waited too long.
	TakeSignInRetries(ctx context.Context, now time.Time, limit int) ([]store.SignInRetry, error)
}

// AutoStartRunner starts a refinement on the backend the project chose for
// automatic refine, as Manager does.
type AutoStartRunner interface {
	StartAuto(ctx context.Context, id model.DisplayID) (*model.Refinement, error)
	RetryAuto(ctx context.Context, retry store.SignInRetry) (*model.Refinement, error)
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

// Tick starts a refinement on every task that is due, then retries the runs
// that were waiting for a sign-in. Runs beyond max_concurrent wait in the
// Manager like manual ones.
func (a *AutoStarter) Tick(ctx context.Context) {
	a.startDue(ctx)
	a.retrySignIn(ctx)
}

func (a *AutoStarter) startDue(ctx context.Context) {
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
	before := a.now().Add(-delay)
	err = startUpTo(limit, func(n int) ([]model.DisplayID, error) {
		return a.st.RefineAutoStartCandidates(ctx, before, n)
	}, func(id model.DisplayID) model.DisplayID { return id }, func(id model.DisplayID) error {
		_, err := a.start.StartAuto(ctx, id)
		switch {
		case err == nil:
			slog.Info("refine auto start: started", "task", id.String())
		case errors.Is(err, ErrUnavailable):
			return err
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// A manual run or a delete got there first.
		default:
			slog.Warn("refine auto start: could not start", "task", id.String(), "err", err)
		}
		return nil
	})
	if err != nil {
		slog.Error("refine auto start: list candidates", "err", err)
	}
}

// startUpTo starts at most limit of what list returns, which is the first n
// candidates. A project that start answers with ErrNoRunner waits, and its
// candidates do not count: they would come first again on every tick and keep
// the other projects from ever starting. Any other error means that nothing
// can start until the server is fixed, so the next tick tries again.
func startUpTo[T any](limit int, list func(n int) ([]T, error), task func(T) model.DisplayID, start func(T) error) error {
	waiting := map[string]bool{}
	tried := map[model.DisplayID]bool{}
	for n, left := limit, limit; ; n *= 2 {
		found, err := list(n)
		if err != nil {
			return err
		}
		for _, c := range found {
			id := task(c)
			if left == 0 {
				return nil
			}
			if waiting[id.Prefix] || tried[id] {
				continue
			}
			tried[id] = true
			err := start(c)
			switch {
			case errors.Is(err, ErrNoRunner):
				waiting[id.Prefix] = true
			case err != nil:
				return nil
			default:
				left--
			}
		}
		if len(waiting) == 0 || left == 0 || len(found) < n {
			return nil
		}
	}
}

// retrySignIn tries again the runs that failed for want of a sign-in and whose
// retry time has come. A run that fails the same way is scheduled again by the
// Manager, so this keeps no state either.
func (a *AutoStarter) retrySignIn(ctx context.Context) {
	limit, err := a.limit(ctx)
	if err != nil {
		slog.Error("refine sign-in retry: read limit", "err", err)
		return
	}
	now := a.now()
	err = startUpTo(limit, func(n int) ([]store.SignInRetry, error) {
		return a.st.TakeSignInRetries(ctx, now, n)
	}, func(r store.SignInRetry) model.DisplayID { return r.Task }, func(r store.SignInRetry) error {
		_, err := a.start.RetryAuto(ctx, r)
		switch {
		case err == nil:
			slog.Info("refine sign-in retry: started", "task", r.Task.String())
		case errors.Is(err, ErrUnavailable):
			return err
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// The owner started a run or the task is gone.
		default:
			slog.Warn("refine sign-in retry: could not start", "task", r.Task.String(), "err", err)
		}
		return nil
	})
	if err != nil {
		slog.Error("refine sign-in retry: list due runs", "err", err)
	}
}
