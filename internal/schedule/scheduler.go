// Package schedule creates tasks from the schedules of a project when their
// cron slots come due.
package schedule

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/cron"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// Store is what the Scheduler needs from the store.
type Store interface {
	ListEnabledSchedules(ctx context.Context) ([]model.Schedule, error)
	FireSchedule(ctx context.Context, id string, slot, handledUntil time.Time) (*model.Task, error)
}

var _ Store = (*store.Store)(nil)

// Scheduler fires the schedules whose slots are due. It keeps no state:
// FireSchedule advances handled_until in the same transaction that creates the
// task, so a restart neither repeats a slot nor loses one, and a server that
// was down creates one task for the latest missed slot.
type Scheduler struct {
	st  Store
	now func() time.Time
}

// New returns a Scheduler.
func New(st Store, now func() time.Time) *Scheduler {
	return &Scheduler{st: st, now: now}
}

// Run ticks once now, then every interval until ctx ends.
func (a *Scheduler) Run(ctx context.Context, every time.Duration) {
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

// Tick fires the latest due slot of every enabled schedule.
func (a *Scheduler) Tick(ctx context.Context) {
	list, err := a.st.ListEnabledSchedules(ctx)
	if err != nil {
		slog.Error("schedule: list schedules", "err", err)
		return
	}
	now := a.now()
	for _, sc := range list {
		cs, err := cron.Parse(sc.Cron)
		if err != nil {
			slog.Warn("schedule: invalid cron expression", "schedule", sc.ID, "cron", sc.Cron, "err", err)
			continue
		}
		slot, ok := cs.Latest(sc.HandledUntil.In(now.Location()), now)
		if !ok {
			continue
		}
		t, err := a.st.FireSchedule(ctx, sc.ID, slot, sc.HandledUntil)
		switch {
		case err == nil:
			if t != nil {
				slog.Info("schedule: created task", "schedule", sc.ID, "task", t.DisplayID, "slot", slot)
			}
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrNotFound):
			// An edit or another tick got there first, or the schedule was deleted.
			slog.Debug("schedule: skipped", "schedule", sc.ID, "err", err)
		default:
			slog.Warn("schedule: could not fire", "schedule", sc.ID, "err", err)
		}
	}
}
