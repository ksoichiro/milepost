package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

// seedTasks creates a project and n tasks titled t1..tn.
func seedTasks(t *testing.T, s *Store, prefix string, n int) {
	t.Helper()
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: prefix, Name: prefix}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		mustTask(t, s, prefix, model.CreateTaskInput{Title: fmt.Sprintf("t%d", i)})
	}
}

// taskOrder returns display IDs of the project's tasks in rank order.
func taskOrder(t *testing.T, s *Store, prefix string) []string {
	t.Helper()
	m := taskRanks(t, s, prefix)
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		if m[a] < m[b] {
			return -1
		}
		return 1
	})
	return ids
}

func taskRanks(t *testing.T, s *Store, prefix string) map[string]string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT t.number, t.rank FROM tasks t JOIN projects p ON p.id = t.project_id WHERE p.prefix = ?`, prefix)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var n int64
		var r string
		if err := rows.Scan(&n, &r); err != nil {
			t.Fatal(err)
		}
		out[model.DisplayID{Prefix: prefix, Number: n}.String()] = r
	}
	return out
}

func assertOrder(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestMoveTaskAfter(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{After: ptr("MV-3")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-2", "MV-3", "MV-1")
}

func TestMoveTaskBefore(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-3"), model.MoveInput{Before: ptr("MV-1")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-3", "MV-1", "MV-2")
	// Moving next to its own current neighbour must still work.
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{Before: ptr("MV-2")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-3", "MV-1", "MV-2")
}

func TestMoveTaskTop(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-3"), model.MoveInput{Position: ptr("top")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-3", "MV-1", "MV-2")
}

func TestMoveTaskBottom(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{Position: ptr("bottom")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-2", "MV-3", "MV-1")
}

func TestMoveTaskRejectsTwoAnchors(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	cases := map[string]model.MoveInput{
		"none":           {},
		"after+before":   {After: ptr("MV-2"), Before: ptr("MV-3")},
		"after+position": {After: ptr("MV-2"), Position: ptr("top")},
		"bad position":   {Position: ptr("middle")},
		"self":           {After: ptr("MV-1")},
		"unknown anchor": {After: ptr("MV-99")},
		"bad anchor":     {After: ptr("nope")},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), in)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestMoveTaskAcrossProjectsRejected(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 2)
	seedTasks(t, s, "OT", 1)
	_, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{After: ptr("OT-1")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestMoveTaskUnknownTask(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 1)
	_, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-9"), model.MoveInput{Position: ptr("top")})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMoveTaskOnlyChangesOneRow(t *testing.T) {
	s := newTestStore(t)
	seedTasks(t, s, "MV", 5)
	seedTasks(t, s, "OT", 2)
	beforeMV, beforeOT := taskRanks(t, s, "MV"), taskRanks(t, s, "OT")
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-4"), model.MoveInput{After: ptr("MV-1")}); err != nil {
		t.Fatal(err)
	}
	afterMV, afterOT := taskRanks(t, s, "MV"), taskRanks(t, s, "OT")
	for id, r := range beforeMV {
		if id != "MV-4" && afterMV[id] != r {
			t.Errorf("rank of %s changed: %q -> %q", id, r, afterMV[id])
		}
	}
	for id, r := range beforeOT {
		if afterOT[id] != r {
			t.Errorf("rank of %s changed: %q -> %q", id, r, afterOT[id])
		}
	}
	if afterMV["MV-4"] == beforeMV["MV-4"] {
		t.Error("moved task rank did not change")
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-1", "MV-4", "MV-2", "MV-3", "MV-5")
}
