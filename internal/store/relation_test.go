package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

func relSetup(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "one"})
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "two"})
	mustTask(t, s, "BBB", model.CreateTaskInput{Title: "other"})
	return s
}

func countEvents(t *testing.T, s *Store, typ string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = ?`, typ).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLinkTasksIsSymmetric(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2")
	if err := s.LinkTasks(t.Context(), "me", a, b, "related"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		from model.DisplayID
		want string
	}{{a, "AAA-2"}, {b, "AAA-1"}} {
		got, err := s.ListRelated(t.Context(), c.from)
		if err != nil || len(got) != 1 || got[0].DisplayID != c.want || got[0].Kind != "related" {
			t.Errorf("ListRelated(%s) = %+v, %v", c.from, got, err)
		}
	}
	for id, other := range map[string]string{"AAA-1": "AAA-2", "AAA-2": "AAA-1"} {
		acts := activityRows(t, s, id)
		last := acts[len(acts)-1]
		if last.Field != "relation" || last.Actor != "me" || strVal(last.NewValue) != other || last.OldValue != nil {
			t.Errorf("%s activity = %+v", id, last)
		}
	}
	if n := countEvents(t, s, "relation.added"); n != 1 {
		t.Errorf("relation.added events = %d, want 1", n)
	}
	d, _ := s.GetTask(t.Context(), a)
	if len(d.Related) != 1 {
		t.Errorf("GetTask related = %+v", d.Related)
	}
}

func TestLinkTasksSelfRejected(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a := mustDisplayID(t, "AAA-1")
	if err := s.LinkTasks(t.Context(), "me", a, a, "related"); !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestLinkTasksKindRejected(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	err := s.LinkTasks(t.Context(), "me", mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), "bogus")
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestLinkTasksDuplicateNoop(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2")
	for _, pair := range [][2]model.DisplayID{{a, b}, {a, b}, {b, a}} {
		if err := s.LinkTasks(t.Context(), "me", pair[0], pair[1], "related"); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.ListRelated(t.Context(), a); len(got) != 1 {
		t.Errorf("related = %+v, want 1", got)
	}
	if n := countEvents(t, s, "relation.added"); n != 1 {
		t.Errorf("relation.added events = %d, want 1", n)
	}
	if n := len(activityRows(t, s, "AAA-1")); n != 2 { // created + relation
		t.Errorf("activity rows = %d, want 2", n)
	}
}

func TestLinkTasksAcrossProjects(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "BBB-1")
	if err := s.LinkTasks(t.Context(), "me", a, b, "related"); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkTasks(t.Context(), "me", a, mustDisplayID(t, "AAA-2"), "related"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListRelated(t.Context(), a)
	if err != nil || len(got) != 2 || got[0].DisplayID != "AAA-2" || got[1].DisplayID != "BBB-1" || got[1].Title != "other" {
		t.Errorf("ListRelated = %+v, %v", got, err)
	}
	if got, _ := s.ListRelated(t.Context(), b); len(got) != 1 || got[0].DisplayID != "AAA-1" {
		t.Errorf("reverse = %+v", got)
	}
}

func TestUnlinkMissingNotFound(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	err := s.UnlinkTasks(t.Context(), "me", mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), "related")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestUnlinkTasksRecordsActivityAndEvent(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "BBB-1")
	if err := s.LinkTasks(t.Context(), "me", a, b, "related"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkTasks(t.Context(), "you", b, a, "related"); err != nil {
		t.Fatal(err)
	}
	for id, other := range map[string]string{"AAA-1": "BBB-1", "BBB-1": "AAA-1"} {
		acts := activityRows(t, s, id)
		last := acts[len(acts)-1]
		if last.Field != "relation" || last.Actor != "you" || strVal(last.OldValue) != other || last.NewValue != nil {
			t.Errorf("%s activity = %+v", id, last)
		}
		if r, _ := s.ListRelated(t.Context(), mustDisplayID(t, id)); len(r) != 0 {
			t.Errorf("%s still related: %+v", id, r)
		}
	}
	if n := countEvents(t, s, "relation.removed"); n != 1 {
		t.Errorf("relation.removed events = %d, want 1", n)
	}
}

func TestLinkTasksBlocksIsDirected(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2")
	// Linked from the dependent side, the same link as "a blocks b".
	if err := s.LinkTasks(t.Context(), "me", b, a, "blocked_by"); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkTasks(t.Context(), "me", a, b, "blocks"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		from       model.DisplayID
		other, knd string
	}{{a, "AAA-2", "blocks"}, {b, "AAA-1", "blocked_by"}} {
		got, err := s.ListRelated(t.Context(), c.from)
		if err != nil || len(got) != 1 || got[0].DisplayID != c.other || got[0].Kind != c.knd {
			t.Errorf("ListRelated(%s) = %+v, %v; want %s %s", c.from, got, err, c.other, c.knd)
		}
	}
	if err := s.UnlinkTasks(t.Context(), "me", b, a, "blocked_by"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListRelated(t.Context(), a); len(got) != 0 {
		t.Errorf("related after unlink = %+v", got)
	}
}

func TestLinkTasksBlocksRejectsCycleAndOtherProject(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "three"})
	a, b, c := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), mustDisplayID(t, "AAA-3")
	for _, p := range [][2]model.DisplayID{{a, b}, {b, c}} {
		if err := s.LinkTasks(t.Context(), "me", p[0], p[1], "blocks"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LinkTasks(t.Context(), "me", c, a, "blocks"); !errors.Is(err, ErrInvalid) {
		t.Errorf("cycle err = %v, want ErrInvalid", err)
	}
	if err := s.LinkTasks(t.Context(), "me", a, mustDisplayID(t, "BBB-1"), "blocks"); !errors.Is(err, ErrInvalid) {
		t.Errorf("cross-project err = %v, want ErrInvalid", err)
	}
}

func TestLinkTasksDuplicatesIsDirected(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	dup, orig := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2")
	// Linked from the original side, the same link as "dup duplicates orig".
	if err := s.LinkTasks(t.Context(), "me", orig, dup, "duplicated_by"); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkTasks(t.Context(), "me", dup, orig, "duplicates"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		from       model.DisplayID
		other, knd string
	}{{dup, "AAA-2", "duplicates"}, {orig, "AAA-1", "duplicated_by"}} {
		got, err := s.ListRelated(t.Context(), c.from)
		if err != nil || len(got) != 1 || got[0].DisplayID != c.other || got[0].Kind != c.knd {
			t.Errorf("ListRelated(%s) = %+v, %v; want %s %s", c.from, got, err, c.other, c.knd)
		}
	}
	if err := s.UnlinkTasks(t.Context(), "me", orig, dup, "duplicated_by"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListRelated(t.Context(), dup); len(got) != 0 {
		t.Errorf("related after unlink = %+v", got)
	}
}

func TestLinkTasksDuplicatesRejectsReverseAndAllowsOtherProject(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2")
	if err := s.LinkTasks(t.Context(), "me", a, b, "duplicates"); err != nil {
		t.Fatal(err)
	}
	// Each task cannot be the duplicate of the other.
	if err := s.LinkTasks(t.Context(), "me", b, a, "duplicates"); !errors.Is(err, ErrInvalid) {
		t.Errorf("reverse err = %v, want ErrInvalid", err)
	}
	// A duplicate has no branch to derive, so it may cross projects.
	if err := s.LinkTasks(t.Context(), "me", a, mustDisplayID(t, "BBB-1"), "duplicates"); err != nil {
		t.Errorf("cross-project err = %v, want nil", err)
	}
}
