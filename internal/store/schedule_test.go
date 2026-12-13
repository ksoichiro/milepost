package store

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

var scheduleNow = time.Date(2026, 11, 13, 10, 30, 0, 0, time.FixedZone("JST", 9*3600))

func mustSchedule(t *testing.T, s *Store, prefix string, in model.CreateScheduleInput) *model.ScheduleSummary {
	t.Helper()
	if in.Cron == "" {
		in.Cron = "0 9 * * *"
	}
	if in.Title == "" {
		in.Title = "Daily report"
	}
	sc, err := s.CreateSchedule(t.Context(), "tester", prefix, in, scheduleNow)
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	return sc
}

func scheduleRow(t *testing.T, s *Store, id string) *model.Schedule {
	t.Helper()
	all, err := s.ListEnabledSchedules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	var sc *model.Schedule
	err = s.readTx(t.Context(), func(tx *sql.Tx) error {
		var err error
		sc, err = scheduleByID(tx, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestCreateScheduleMakesTemplateAndSchedule(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{Body: ptr("Report for {date}")})
	if sc.Template.DisplayID != "AAA-1" || sc.Template.Title != "Daily report" || sc.Cron != "0 9 * * *" ||
		!sc.Enabled || sc.SkipIfOpen || sc.Status != nil || sc.LastTask != nil {
		t.Fatalf("summary = %+v", sc)
	}
	// The slots are computed in the location of now.
	want := []time.Time{
		time.Date(2026, 11, 14, 9, 0, 0, 0, scheduleNow.Location()),
		time.Date(2026, 11, 15, 9, 0, 0, 0, scheduleNow.Location()),
		time.Date(2026, 11, 16, 9, 0, 0, 0, scheduleNow.Location()),
	}
	if len(sc.NextRuns) != 3 {
		t.Fatalf("next runs = %v", sc.NextRuns)
	}
	for i := range want {
		if !sc.NextRuns[i].Equal(want[i]) || sc.NextRuns[i].Location() != scheduleNow.Location() {
			t.Errorf("next run %d = %v, want %v", i, sc.NextRuns[i], want[i])
		}
	}
	row := scheduleRow(t, s, sc.ID)
	if !row.HandledUntil.Equal(scheduleNow) || row.TemplateTaskID != sc.Template.ID {
		t.Errorf("row = %+v", row)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'schedule.created' AND task_id = ?
		AND json_extract(payload, '$.template_display_id') = 'AAA-1' AND json_extract(payload, '$.id') = ?`, sc.Template.ID, sc.ID); n != 1 {
		t.Errorf("schedule.created events = %d", n)
	}
	tpl, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-1"))
	if err != nil || tpl.Body == nil || *tpl.Body != "Report for {date}" {
		t.Fatalf("template = %+v, %v", tpl, err)
	}
}

func TestCreateScheduleRefusals(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "INB")
	if _, err := setInbox(t, s, "INB", true); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		prefix string
		in     model.CreateScheduleInput
	}{
		{"empty title", "AAA", model.CreateScheduleInput{Title: " ", Cron: "* * * * *"}},
		{"bad cron", "AAA", model.CreateScheduleInput{Title: "x", Cron: "61 * * * *"}},
		{"five fields", "AAA", model.CreateScheduleInput{Title: "x", Cron: "* * *"}},
		{"unknown status", "AAA", model.CreateScheduleInput{Title: "x", Cron: "* * * * *", Status: ptr("Nope")}},
		{"inbox", "INB", model.CreateScheduleInput{Title: "x", Cron: "* * * * *"}},
	}
	for _, c := range cases {
		if _, err := s.CreateSchedule(t.Context(), "tester", c.prefix, c.in, scheduleNow); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", c.name, err)
		}
	}
	if _, err := s.CreateSchedule(t.Context(), "tester", "ZZZ", model.CreateScheduleInput{Title: "x", Cron: "* * * * *"}, scheduleNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project err = %v, want ErrNotFound", err)
	}
	// A refusal leaves no template task behind.
	if n := countRows(t, s, `SELECT COUNT(*) FROM tasks`); n != 0 {
		t.Errorf("tasks after refusals = %d, want 0", n)
	}
}

func TestListSchedulesOrderAndDisabled(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	mustSchedule(t, s, "AAA", model.CreateScheduleInput{Title: "beta"})
	off := mustSchedule(t, s, "AAA", model.CreateScheduleInput{Title: "Alpha", Enabled: ptr(false), Status: ptr("Todo")})
	mustSchedule(t, s, "BBB", model.CreateScheduleInput{Title: "other"})
	got, err := s.ListSchedules(t.Context(), "AAA", scheduleNow)
	if err != nil || len(got) != 2 {
		t.Fatalf("list = %+v, %v", got, err)
	}
	if got[0].ID != off.ID || got[1].Template.Title != "beta" {
		t.Errorf("order = %s, %s", got[0].Template.Title, got[1].Template.Title)
	}
	if got[0].NextRuns == nil || len(got[0].NextRuns) != 0 || got[0].Status == nil || *got[0].Status != "Todo" {
		t.Errorf("disabled summary = %+v", got[0])
	}
	if _, err := s.ListSchedules(t.Context(), "ZZZ", scheduleNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project err = %v", err)
	}
}

func TestUpdateSchedule(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{Status: ptr("Todo")})
	later := scheduleNow.Add(3 * time.Hour)
	up := func(in model.UpdateScheduleInput) *model.ScheduleSummary {
		t.Helper()
		got, err := s.UpdateSchedule(t.Context(), "tester", sc.ID, in, later)
		if err != nil {
			t.Fatalf("UpdateSchedule: %v", err)
		}
		return got
	}
	handled := func() time.Time {
		var h time.Time
		err := s.readTx(t.Context(), func(tx *sql.Tx) error {
			x, err := scheduleByID(tx, sc.ID)
			if x != nil {
				h = x.HandledUntil
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	// Fields that do not restart the schedule keep handled_until.
	got := up(model.UpdateScheduleInput{SkipIfOpen: ptr(true), ClearStatus: true})
	if !got.SkipIfOpen || got.Status != nil || !handled().Equal(scheduleNow) {
		t.Errorf("after skip/clear: %+v handled %v", got, handled())
	}
	got = up(model.UpdateScheduleInput{Status: ptr("In Progress")})
	if got.Status == nil || *got.Status != "In Progress" {
		t.Errorf("status = %v", got.Status)
	}
	// The same expression is no change.
	up(model.UpdateScheduleInput{Cron: ptr("0 9 * * *")})
	if !handled().Equal(scheduleNow) {
		t.Errorf("same cron moved handled_until to %v", handled())
	}
	got = up(model.UpdateScheduleInput{Cron: ptr("30 18 * * *")})
	if got.Cron != "30 18 * * *" || !handled().Equal(later) {
		t.Errorf("new cron: %s handled %v", got.Cron, handled())
	}
	// Disabling keeps it, enabling again restarts from now.
	up(model.UpdateScheduleInput{Enabled: ptr(false)})
	if !handled().Equal(later) {
		t.Errorf("disable moved handled_until to %v", handled())
	}
	much := later.Add(48 * time.Hour)
	if _, err := s.UpdateSchedule(t.Context(), "tester", sc.ID, model.UpdateScheduleInput{Enabled: ptr(true)}, much); err != nil {
		t.Fatal(err)
	}
	if !handled().Equal(much) {
		t.Errorf("enable: handled %v, want %v", handled(), much)
	}

	for name, in := range map[string]model.UpdateScheduleInput{
		"bad cron":       {Cron: ptr("nope")},
		"unknown status": {Status: ptr("Nope")},
		"both":           {Status: ptr("Todo"), ClearStatus: true},
	} {
		if _, err := s.UpdateSchedule(t.Context(), "tester", sc.ID, in, later); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.UpdateSchedule(t.Context(), "tester", "missing", model.UpdateScheduleInput{}, later); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id err = %v, want ErrNotFound", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'schedule.updated'`); n < 5 {
		t.Errorf("schedule.updated events = %d", n)
	}
}

func TestDeleteScheduleRemovesTemplateKeepsGeneratedTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	slot := scheduleNow.Add(-time.Hour)
	gen, err := s.FireSchedule(t.Context(), sc.ID, slot, scheduleNow)
	if err != nil || gen == nil {
		t.Fatalf("FireSchedule = %v, %v", gen, err)
	}
	if err := s.DeleteSchedule(t.Context(), "tester", sc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-1")); !errors.Is(err, ErrNotFound) {
		t.Errorf("template after delete err = %v, want ErrNotFound", err)
	}
	d, err := s.GetTask(t.Context(), mustDisplayID(t, gen.DisplayID))
	if err != nil || d.ScheduleRun != nil {
		t.Fatalf("generated task = %+v, %v", d, err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM schedules`) + countRows(t, s, `SELECT COUNT(*) FROM schedule_runs`); n != 0 {
		t.Errorf("schedule rows left = %d", n)
	}
	for _, typ := range []string{"schedule.deleted", "task.deleted"} {
		if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = ?`, typ); n != 1 {
			t.Errorf("%s events = %d", typ, n)
		}
	}
	if err := s.DeleteSchedule(t.Context(), "tester", sc.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestDeleteScheduleWithTemplateChildrenConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "child", Parent: ptr("AAA-1")})
	if err := s.DeleteSchedule(t.Context(), "tester", sc.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
	if got, err := s.ListSchedules(t.Context(), "AAA", scheduleNow); err != nil || len(got) != 1 {
		t.Errorf("schedules after refused delete = %v, %v", got, err)
	}
}

func TestScheduleTemplateIsHiddenEverywhere(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustMilestone(t, s, "AAA", "v1")
	mustLabel(t, s, "AAA", "ops")
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "ordinary uniqueword"})
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{Title: "template uniqueword"})
	// Put the template into the counted sets: a milestone, a label, an open status.
	mustUpdate(t, s, sc.Template.DisplayID, model.UpdateTaskInput{Milestone: ptr("v1"), Labels: &[]string{"ops"}, Status: ptr("Todo")})

	page, err := s.ListTasks(t.Context(), model.ListOptions{})
	if err != nil || len(page.Items) != 1 || page.Items[0].DisplayID != "AAA-1" {
		t.Fatalf("ListTasks = %+v, %v", page, err)
	}
	for _, q := range []string{"uniqueword", sc.Template.DisplayID, "template"} {
		hits, err := s.SearchTasks(t.Context(), q, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.Task.DisplayID == sc.Template.DisplayID {
				t.Errorf("search %q found the template", q)
			}
		}
	}
	projects, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil || len(projects) != 1 || projects[0].OpenTaskCount != 1 {
		t.Errorf("project summaries = %+v, %v", projects, err)
	}
	ms, err := s.ListMilestoneSummaries(t.Context(), "AAA")
	if err != nil || len(ms) != 1 || ms[0].OpenTaskCount != 0 || ms[0].DoneTaskCount != 0 {
		t.Errorf("milestone summaries = %+v, %v", ms, err)
	}
	ls, err := s.ListLabelSummaries(t.Context(), "AAA")
	if err != nil || len(ls) != 1 || ls[0].OpenTaskCount != 0 {
		t.Errorf("label summaries = %+v, %v", ls, err)
	}
	// The template is still a task for a direct read.
	if _, err := s.GetTask(t.Context(), mustDisplayID(t, sc.Template.DisplayID)); err != nil {
		t.Errorf("GetTask template: %v", err)
	}
}

func TestScheduleTemplateIsNotAnAutomationCandidate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	enableAgentAutoStart(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	mustUpdate(t, s, sc.Template.DisplayID, model.UpdateTaskInput{Status: ptr("Todo")})
	if got := candidateIDs(t, s, time.Now().Add(-time.Hour)); len(got) != 0 {
		t.Errorf("agent candidates = %v, want none", got)
	}
	// A task made from it is a candidate once it is in a todo status.
	gen, err := s.FireSchedule(t.Context(), sc.ID, scheduleNow.Add(-time.Minute), scheduleNow)
	if err != nil || gen == nil {
		t.Fatal(gen, err)
	}
	mustUpdate(t, s, gen.DisplayID, model.UpdateTaskInput{Status: ptr("Todo")})
	if got := candidateIDs(t, s, time.Now().Add(-time.Hour)); !slices.Equal(got, []string{gen.DisplayID}) {
		t.Errorf("agent candidates = %v, want [%s]", got, gen.DisplayID)
	}
}

func TestScheduleTemplateIsNotARefineCandidate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	autoStartTask(t, s, "AAA") // AAA-1, an old backlog task
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	old := formatTime(time.Now().Add(-2 * time.Hour))
	if _, err := s.DB().Exec(`UPDATE tasks SET created_at = ?`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE activity SET at = ?`, old); err != nil {
		t.Fatal(err)
	}
	got := autoStartDue(t, s)
	if len(got) != 1 || got[0].String() != "AAA-1" {
		t.Errorf("candidates = %v, want [AAA-1] and not the template %s", got, sc.Template.DisplayID)
	}
}

func TestMoveTaskToProjectRefusesScheduleTemplate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	_, err := s.MoveTaskToProject(t.Context(), "tester", mustDisplayID(t, sc.Template.DisplayID), model.MoveTaskToProjectInput{Project: "BBB"})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

func TestFireScheduleCopiesTemplate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustMilestone(t, s, "AAA", "v1")
	mustLabel(t, s, "AAA", "ops")
	mustLabel(t, s, "AAA", "weekly")
	if _, err := s.CreateTaskType(t.Context(), "tester", "AAA", model.CreateTypeInput{Name: "chore"}); err != nil {
		t.Fatal(err)
	}
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{
		Title: "Report {date}", Body: ptr("Fill in {date}, again {date}"), Status: ptr("Todo")})
	mustUpdate(t, s, sc.Template.DisplayID, model.UpdateTaskInput{
		Type: ptr("chore"), Priority: ptr("P1"), Milestone: ptr("v1"), Labels: &[]string{"ops", "weekly"}})

	slot := time.Date(2026, 11, 13, 23, 30, 0, 0, scheduleNow.Location())
	gen, err := s.FireSchedule(t.Context(), sc.ID, slot, scheduleNow)
	if err != nil || gen == nil {
		t.Fatalf("FireSchedule = %v, %v", gen, err)
	}
	// The slot is already local time: no conversion to UTC moves the date.
	if gen.Title != "Report 2026-11-13" || gen.Body == nil || *gen.Body != "Fill in 2026-11-13, again 2026-11-13" {
		t.Errorf("title/body = %q / %v", gen.Title, gen.Body)
	}
	if gen.TypeName != "chore" || gen.Priority == nil || *gen.Priority != "P1" || gen.MilestoneName == nil || *gen.MilestoneName != "v1" ||
		gen.StatusName != "Todo" || !slices.Equal(labelNamesOf(gen), []string{"ops", "weekly"}) {
		t.Errorf("generated = %+v", gen)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE task_id = ? AND actor = ?`, gen.ID, model.ScheduleActor); n == 0 {
		t.Errorf("no activity by %s", model.ScheduleActor)
	}
	// The template keeps its own text.
	tpl, err := s.GetTask(t.Context(), mustDisplayID(t, sc.Template.DisplayID))
	if err != nil || tpl.Title != "Report {date}" {
		t.Errorf("template = %+v, %v", tpl, err)
	}
	row := scheduleRow(t, s, sc.ID)
	if !row.HandledUntil.Equal(slot) {
		t.Errorf("handled_until = %v, want %v", row.HandledUntil, slot)
	}
	d, err := s.GetTask(t.Context(), mustDisplayID(t, gen.DisplayID))
	if err != nil || d.ScheduleRun == nil || d.ScheduleRun.ScheduleID != sc.ID || d.ScheduleRun.TemplateDisplayID != sc.Template.DisplayID ||
		d.ScheduleRun.TemplateTitle != "Report {date}" || !d.ScheduleRun.SlotAt.Equal(slot) || d.ScheduleTemplate != nil {
		t.Errorf("generated detail = %+v, %v", d.ScheduleRun, err)
	}
	td, err := s.GetTask(t.Context(), mustDisplayID(t, sc.Template.DisplayID))
	if err != nil || td.ScheduleTemplate == nil || td.ScheduleTemplate.ScheduleID != sc.ID || td.ScheduleRun != nil {
		t.Errorf("template detail = %+v, %v", td.ScheduleTemplate, err)
	}
	list, err := s.ListSchedules(t.Context(), "AAA", scheduleNow)
	if err != nil || len(list) != 1 || list[0].LastTask == nil || list[0].LastTask.DisplayID != gen.DisplayID ||
		list[0].LastTask.StatusCategory != model.CategoryTodo || !list[0].LastTask.SlotAt.Equal(slot) {
		t.Errorf("last task = %+v, %v", list, err)
	}
}

func TestFireScheduleUsesProjectDefaultStatus(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	gen, err := s.FireSchedule(t.Context(), sc.ID, scheduleNow, scheduleNow)
	if err != nil || gen == nil {
		t.Fatal(gen, err)
	}
	if def := statusByName(t, s, "AAA", gen.StatusName); !def.IsDefault {
		t.Errorf("status %q is not the default", gen.StatusName)
	}
	if gen.Number != 2 {
		t.Errorf("number = %d, want 2", gen.Number)
	}
}

func TestFireScheduleConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	slot := scheduleNow.Add(time.Minute)

	if _, err := s.FireSchedule(t.Context(), "missing", slot, scheduleNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id err = %v, want ErrNotFound", err)
	}
	if gen, err := s.FireSchedule(t.Context(), sc.ID, slot, scheduleNow.Add(-time.Hour)); !errors.Is(err, ErrConflict) || gen != nil {
		t.Errorf("stale handled_until = %v, %v; want ErrConflict", gen, err)
	}
	if gen, err := s.FireSchedule(t.Context(), sc.ID, slot, scheduleNow); err != nil || gen == nil {
		t.Fatal(gen, err)
	}
	// A second tick that read the same handled_until loses.
	if gen, err := s.FireSchedule(t.Context(), sc.ID, slot, scheduleNow); !errors.Is(err, ErrConflict) || gen != nil {
		t.Errorf("repeated fire = %v, %v; want ErrConflict", gen, err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM schedule_runs`); n != 1 {
		t.Errorf("runs = %d, want 1", n)
	}
	off, err := s.UpdateSchedule(t.Context(), "tester", sc.ID, model.UpdateScheduleInput{Enabled: ptr(false)}, scheduleNow)
	if err != nil {
		t.Fatal(err)
	}
	if gen, err := s.FireSchedule(t.Context(), off.ID, slot.Add(time.Minute), slot); !errors.Is(err, ErrConflict) || gen != nil {
		t.Errorf("disabled fire = %v, %v; want ErrConflict", gen, err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM schedule_runs`); n != 1 {
		t.Errorf("runs after disabled fire = %d, want 1", n)
	}
}

func TestFireScheduleSkipIfOpen(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	sc := mustSchedule(t, s, "AAA", model.CreateScheduleInput{SkipIfOpen: ptr(true)})
	slot1 := scheduleNow.Add(time.Hour)
	slot2 := slot1.Add(time.Hour)
	slot3 := slot2.Add(time.Hour)

	first, err := s.FireSchedule(t.Context(), sc.ID, slot1, scheduleNow)
	if err != nil || first == nil {
		t.Fatal(first, err)
	}
	// The first task is still open: the slot is skipped but handled.
	if gen, err := s.FireSchedule(t.Context(), sc.ID, slot2, slot1); err != nil || gen != nil {
		t.Fatalf("skipped fire = %v, %v; want nil, nil", gen, err)
	}
	if h := scheduleRow(t, s, sc.ID).HandledUntil; !h.Equal(slot2) {
		t.Errorf("handled_until after skip = %v, want %v", h, slot2)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM schedule_runs`); n != 1 {
		t.Errorf("runs = %d, want 1", n)
	}
	mustUpdate(t, s, first.DisplayID, model.UpdateTaskInput{Status: ptr("Done")})
	second, err := s.FireSchedule(t.Context(), sc.ID, slot3, slot2)
	if err != nil || second == nil {
		t.Fatalf("fire after done = %v, %v", second, err)
	}
	// Canceled counts as finished too.
	mustUpdate(t, s, second.DisplayID, model.UpdateTaskInput{Status: ptr("Canceled")})
	if third, err := s.FireSchedule(t.Context(), sc.ID, slot3.Add(time.Hour), slot3); err != nil || third == nil {
		t.Fatalf("fire after canceled = %v, %v", third, err)
	}
}

func TestListEnabledSchedules(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	on := mustSchedule(t, s, "AAA", model.CreateScheduleInput{})
	mustSchedule(t, s, "AAA", model.CreateScheduleInput{Title: "off", Enabled: ptr(false)})
	mustSchedule(t, s, "BBB", model.CreateScheduleInput{Title: "archived"})
	if _, err := s.UpdateProject(t.Context(), "tester", "BBB", model.UpdateProjectInput{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListEnabledSchedules(t.Context())
	if err != nil || len(got) != 1 || got[0].ID != on.ID {
		t.Errorf("enabled = %+v, %v", got, err)
	}
	empty := newTestStore(t)
	if got, err := empty.ListEnabledSchedules(t.Context()); err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty = %#v, %v", got, err)
	}
}
