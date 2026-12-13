package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func mustMilestone(t *testing.T, s *Store, prefix, name string) *model.Milestone {
	t.Helper()
	m, err := s.CreateMilestone(t.Context(), "tester", prefix, model.CreateMilestoneInput{Name: name})
	if err != nil {
		t.Fatalf("CreateMilestone(%q): %v", name, err)
	}
	return m
}

func milestoneNames(t *testing.T, s *Store, prefix string) []string {
	t.Helper()
	ms, err := s.ListMilestones(t.Context(), prefix)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

func TestCreateMilestoneAppendsInOrder(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	a, b, c := mustMilestone(t, s, "MS", "v1"), mustMilestone(t, s, "MS", "v2"), mustMilestone(t, s, "MS", "v3")
	if a.Rank >= b.Rank || b.Rank >= c.Rank {
		t.Fatalf("ranks not increasing: %q %q %q", a.Rank, b.Rank, c.Rank)
	}
	assertOrder(t, milestoneNames(t, s, "MS"), "v1", "v2", "v3")
	if _, err := s.CreateMilestone(t.Context(), "tester", "MS", model.CreateMilestoneInput{Name: "V1"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate name err = %v, want ErrConflict", err)
	}
}

func TestMilestoneComplete(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	m := mustMilestone(t, s, "MS", "v1")
	got, err := s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{Completed: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if got.CompletedAt == nil {
		t.Fatal("CompletedAt not set")
	}
	first := *got.CompletedAt
	got, _ = s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{Completed: ptr(true)})
	if got.CompletedAt == nil || !got.CompletedAt.Equal(first) {
		t.Fatalf("CompletedAt changed on repeat: %v vs %v", got.CompletedAt, first)
	}
	got, err = s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{Completed: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if got.CompletedAt != nil {
		t.Fatalf("CompletedAt = %v, want nil", got.CompletedAt)
	}
}

func TestMilestoneBadDate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	if _, err := s.CreateMilestone(t.Context(), "tester", "MS", model.CreateMilestoneInput{Name: "x", TargetDate: ptr("2026-13-01")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("create err = %v, want ErrInvalid", err)
	}
	m := mustMilestone(t, s, "MS", "v1")
	if _, err := s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{TargetDate: ptr("2026-13-01")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("update err = %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{TargetDate: ptr("2026-12-01"), ClearTargetDate: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("set+clear err = %v, want ErrInvalid", err)
	}
	got, err := s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{TargetDate: ptr("2026-12-01")})
	if err != nil || got.TargetDate == nil || *got.TargetDate != "2026-12-01" {
		t.Fatalf("set date = %v, %v", got, err)
	}
	got, err = s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{ClearTargetDate: true})
	if err != nil || got.TargetDate != nil {
		t.Fatalf("clear date = %v, %v", got, err)
	}
	if _, err := s.UpdateMilestone(t.Context(), "tester", "nope", model.UpdateMilestoneInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id err = %v, want ErrNotFound", err)
	}
}

func TestDeleteMilestoneDetachesTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	m := mustMilestone(t, s, "MS", "v1")
	task := mustTask(t, s, "MS", model.CreateTaskInput{Title: "in v1", Milestone: ptr("v1")})
	if task.MilestoneID == nil {
		t.Fatal("task has no milestone")
	}
	if err := s.DeleteMilestone(t.Context(), "tester", m.ID); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), mustDisplayID(t, task.DisplayID))
	if err != nil {
		t.Fatal(err)
	}
	if d.MilestoneID != nil || d.MilestoneName != nil {
		t.Fatalf("milestone still set: %v", d.MilestoneID)
	}
	last := d.Activity[len(d.Activity)-1]
	if last.Field != "milestone" || last.OldValue == nil || *last.OldValue != "v1" || last.NewValue != nil {
		t.Fatalf("activity = %+v", last)
	}
	if err := s.DeleteMilestone(t.Context(), "tester", m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestMoveMilestone(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	a, b, c := mustMilestone(t, s, "MS", "a"), mustMilestone(t, s, "MS", "b"), mustMilestone(t, s, "MS", "c")
	mv := func(id string, in model.MoveInput) {
		t.Helper()
		if _, err := s.MoveMilestone(t.Context(), "tester", id, in); err != nil {
			t.Fatal(err)
		}
	}
	mv(a.ID, model.MoveInput{After: &c.ID})
	assertOrder(t, milestoneNames(t, s, "MS"), "b", "c", "a")
	mv(c.ID, model.MoveInput{Before: &b.ID})
	assertOrder(t, milestoneNames(t, s, "MS"), "c", "b", "a")
	mv(a.ID, model.MoveInput{Position: ptr("top")})
	assertOrder(t, milestoneNames(t, s, "MS"), "a", "c", "b")
	mv(a.ID, model.MoveInput{Position: ptr("bottom")})
	assertOrder(t, milestoneNames(t, s, "MS"), "c", "b", "a")

	seedTasks(t, s, "OT", 0)
	other := mustMilestone(t, s, "OT", "o")
	for name, in := range map[string]model.MoveInput{
		"self":          {After: &a.ID},
		"cross project": {After: &other.ID},
		"none":          {},
	} {
		if _, err := s.MoveMilestone(t.Context(), "tester", a.ID, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestUpdateMilestoneNoChangeWritesNoEvent(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	m := mustMilestone(t, s, "MS", "v1")
	got, err := s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{Name: &m.Name})
	if err != nil {
		t.Fatal(err)
	}
	if !got.UpdatedAt.Equal(m.UpdatedAt) {
		t.Errorf("updated_at moved from %v to %v on a no-op update", m.UpdatedAt, got.UpdatedAt)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = 'milestone.updated'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("milestone.updated events = %d, err %v; want 0", n, err)
	}
	if _, err := s.UpdateMilestone(t.Context(), "tester", m.ID, model.UpdateMilestoneInput{Description: ptr("d")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = 'milestone.updated'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("milestone.updated events after a change = %d, err %v; want 1", n, err)
	}
}

func TestListMilestoneSummariesCounts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	m := mustMilestone(t, s, "MS", "v1")
	empty := mustMilestone(t, s, "MS", "v2")
	for _, in := range []model.CreateTaskInput{
		{Title: "a", Milestone: &m.Name},
		{Title: "b", Status: ptr("In Progress"), Milestone: &m.Name},
		{Title: "c", Status: ptr("Done"), Milestone: &m.Name},
		{Title: "d", Status: ptr("Canceled"), Milestone: &m.Name},
		{Title: "unassigned"},
	} {
		mustTask(t, s, "MS", in)
	}
	got, err := s.ListMilestoneSummaries(t.Context(), "MS")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != m.ID || got[1].ID != empty.ID {
		t.Fatalf("summaries = %+v", got)
	}
	if got[0].OpenTaskCount != 2 || got[0].DoneTaskCount != 1 {
		t.Fatalf("v1 counts open=%d done=%d, want 2, 1", got[0].OpenTaskCount, got[0].DoneTaskCount)
	}
	if got[1].OpenTaskCount != 0 || got[1].DoneTaskCount != 0 {
		t.Fatalf("v2 counts = %d, %d, want 0, 0", got[1].OpenTaskCount, got[1].DoneTaskCount)
	}
}

func TestListMilestoneSummariesEmptyProjectIsEmptySlice(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MS", 0)
	got, err := s.ListMilestoneSummaries(t.Context(), "MS")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got = %#v, %v", got, err)
	}
}
