package schedule_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/schedule"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m.Run)) }

var loc = time.FixedZone("JST", 9*3600)

func at(day, hour, min, sec int) time.Time {
	return time.Date(2026, 11, day, hour, min, sec, 0, loc)
}

func ptr[T any](v T) *T { return &v }

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func mkProject(t *testing.T, st *store.Store, in model.CreateProjectInput) {
	t.Helper()
	if _, err := st.CreateProject(t.Context(), "tester", in); err != nil {
		t.Fatal(err)
	}
}

func mkSchedule(t *testing.T, st *store.Store, in model.CreateScheduleInput) {
	t.Helper()
	// Created the evening before the first slot of every test.
	if _, err := st.CreateSchedule(t.Context(), "tester", "SCH", in, at(1, 8, 0, 0)); err != nil {
		t.Fatal(err)
	}
}

// generated returns the tasks that are not the template (SCH-1).
func generated(t *testing.T, st *store.Store) []model.Task {
	t.Helper()
	page, err := st.ListTasks(t.Context(), model.ListOptions{Query: "open:all", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Task
	for _, tk := range page.Items {
		if tk.DisplayID != "SCH-1" {
			out = append(out, tk)
		}
	}
	return out
}

func newClock(now time.Time) (*time.Time, func() time.Time) {
	c := now
	return &c, func() time.Time { return c }
}

func TestFiresOnceAcrossTicksAndRestart(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch"})
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Report {date}", Cron: "0 9 * * *"})
	clock, now := newClock(at(1, 8, 59, 0))
	s := schedule.New(st, now)
	s.Tick(t.Context())
	if got := generated(t, st); len(got) != 0 {
		t.Fatalf("before the slot: %d tasks", len(got))
	}
	*clock = at(1, 9, 0, 0)
	s.Tick(t.Context())
	got := generated(t, st)
	if len(got) != 1 || got[0].Title != "Report 2026-11-01" {
		t.Fatalf("at the slot: %+v", got)
	}
	*clock = at(1, 9, 0, 30)
	s.Tick(t.Context())
	schedule.New(st, now).Tick(t.Context()) // a restart
	if got := generated(t, st); len(got) != 1 {
		t.Fatalf("after another tick and a restart: %d tasks", len(got))
	}
}

func TestDowntimeCreatesOneTaskForLatestSlot(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch"})
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Report {date}", Cron: "0 9 * * *"})
	_, now := newClock(at(4, 10, 0, 0))
	schedule.New(st, now).Tick(t.Context())
	got := generated(t, st)
	if len(got) != 1 || got[0].Title != "Report 2026-11-04" {
		t.Fatalf("tasks = %+v", got)
	}
}

func TestSkipIfOpen(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch"})
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Report", Cron: "0 9 * * *", SkipIfOpen: ptr(true)})
	clock, now := newClock(at(1, 9, 0, 0))
	s := schedule.New(st, now)
	s.Tick(t.Context())
	*clock = at(2, 9, 0, 0)
	s.Tick(t.Context())
	got := generated(t, st)
	if len(got) != 1 {
		t.Fatalf("second slot with the first task open: %d tasks", len(got))
	}
	id, err := model.ParseDisplayID(got[0].DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateTask(t.Context(), "tester", id, model.UpdateTaskInput{Status: ptr("Done")}); err != nil {
		t.Fatal(err)
	}
	*clock = at(3, 9, 0, 0)
	s.Tick(t.Context())
	if got := generated(t, st); len(got) != 2 {
		t.Fatalf("third slot after the first task is done: %d tasks", len(got))
	}
}

func TestDisabledScheduleCreatesNothing(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch"})
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Report", Cron: "0 9 * * *", Enabled: ptr(false)})
	_, now := newClock(at(3, 10, 0, 0))
	schedule.New(st, now).Tick(t.Context())
	if got := generated(t, st); len(got) != 0 {
		t.Fatalf("disabled schedule created %d tasks", len(got))
	}
}

func TestTodoStatusFeedsAutoStart(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch", RepoPath: ptr(t.TempDir())})
	if _, err := st.UpdateProject(t.Context(), "tester", "SCH", model.UpdateProjectInput{AgentAutoStart: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	candidates := func() []string {
		t.Helper()
		cs, err := st.AutoStartCandidates(t.Context(), time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range cs {
			ids = append(ids, c.DisplayID.String())
		}
		return ids
	}
	// The default status is Backlog, so nothing is left for an agent, and the
	// template itself is never a candidate.
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Backlog report", Cron: "0 9 * * *"})
	_, now := newClock(at(1, 9, 0, 0))
	schedule.New(st, now).Tick(t.Context())
	if got := candidates(); len(got) != 0 {
		t.Fatalf("backlog task is a candidate: %v", got)
	}
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Todo report", Cron: "0 9 * * *", Status: ptr("Todo")})
	schedule.New(st, now).Tick(t.Context())
	if got := candidates(); len(got) != 1 {
		t.Fatalf("candidates = %v, want the one todo task", got)
	}
}

func TestRunTicksImmediatelyAndStopsOnCancel(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch"})
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Report {date}", Cron: "0 9 * * *"})
	_, now := newClock(at(1, 9, 0, 0))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		schedule.New(st, now).Run(ctx, time.Hour)
		close(done)
	}()
	// The first tick runs before the first interval elapses.
	deadline := time.After(5 * time.Second)
	for len(generated(t, st)) == 0 {
		select {
		case <-deadline:
			t.Fatal("Run did not tick right away")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if got := generated(t, st); len(got) != 1 {
		t.Fatalf("tasks = %d, want 1", len(got))
	}
}

func TestRunTicksEveryInterval(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	mkProject(t, st, model.CreateProjectInput{Prefix: "SCH", Name: "Sch"})
	mkSchedule(t, st, model.CreateScheduleInput{Title: "Report {date}", Cron: "0 9 * * *"})
	clock, now := newClock(at(1, 8, 0, 0))
	var mu sync.Mutex
	locked := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		schedule.New(st, locked).Run(ctx, 20*time.Millisecond)
		close(done)
	}()
	// Nothing is due yet. Move the clock past the slot and wait for a later tick.
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	*clock = at(1, 9, 0, 0)
	mu.Unlock()
	deadline := time.After(5 * time.Second)
	for len(generated(t, st)) == 0 {
		select {
		case <-deadline:
			t.Fatal("no later tick fired the slot")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done
}
