package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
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
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{After: ptr("MV-3")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-2", "MV-3", "MV-1")
}

func TestMoveTaskBefore(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-3"), model.MoveInput{Position: ptr("top")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-3", "MV-1", "MV-2")
}

func TestMoveTaskBottom(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MV", 3)
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{Position: ptr("bottom")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "MV"), "MV-2", "MV-3", "MV-1")
}

func TestMoveTaskRejectsTwoAnchors(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MV", 2)
	seedTasks(t, s, "OT", 1)
	_, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-1"), model.MoveInput{After: ptr("OT-1")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestMoveTaskUnknownTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MV", 1)
	_, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "MV-9"), model.MoveInput{Position: ptr("top")})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMoveTaskOnlyChangesOneRow(t *testing.T) {
	t.Parallel()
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

// statusNames returns a project's status names in rank order.
func statusNames(t *testing.T, s *Store, prefix string) []string {
	t.Helper()
	sts, err := s.ListStatuses(t.Context(), prefix)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(sts))
	for i, st := range sts {
		names[i] = st.Name
	}
	return names
}

func statusIDByName(t *testing.T, s *Store, prefix, name string) string {
	t.Helper()
	sts, err := s.ListStatuses(t.Context(), prefix)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sts {
		if st.Name == name {
			return st.ID
		}
	}
	t.Fatalf("status %q not found in %s", name, prefix)
	return ""
}

func seedProject(t *testing.T, s *Store, prefix string) {
	t.Helper()
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: prefix, Name: prefix}); err != nil {
		t.Fatal(err)
	}
}

func TestMoveStatusBeforeAndAfter(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedProject(t, s, "MS")
	done := statusIDByName(t, s, "MS", "Done")
	todo := statusIDByName(t, s, "MS", "Todo")
	if _, err := s.MoveStatus(t.Context(), "tester", done, model.MoveInput{Before: ptr(todo)}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, statusNames(t, s, "MS"), "Backlog", "Done", "Todo", "In Progress", "Waiting", "Canceled")
	if _, err := s.MoveStatus(t.Context(), "tester", done, model.MoveInput{After: ptr(todo)}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, statusNames(t, s, "MS"), "Backlog", "Todo", "Done", "In Progress", "Waiting", "Canceled")
}

func TestMoveStatusTopBottom(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedProject(t, s, "MS")
	canceled := statusIDByName(t, s, "MS", "Canceled")
	backlog := statusIDByName(t, s, "MS", "Backlog")
	if _, err := s.MoveStatus(t.Context(), "tester", canceled, model.MoveInput{Position: ptr("top")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, statusNames(t, s, "MS"), "Canceled", "Backlog", "Todo", "In Progress", "Waiting", "Done")
	if _, err := s.MoveStatus(t.Context(), "tester", backlog, model.MoveInput{Position: ptr("bottom")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, statusNames(t, s, "MS"), "Canceled", "Todo", "In Progress", "Waiting", "Done", "Backlog")
}

func TestMoveStatusRejectsSelfAnchor(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedProject(t, s, "MS")
	todo := statusIDByName(t, s, "MS", "Todo")
	_, err := s.MoveStatus(t.Context(), "tester", todo, model.MoveInput{After: ptr(todo)})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestMoveStatusAnchorFromOtherProjectIsInvalid(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedProject(t, s, "MS")
	seedProject(t, s, "OT")
	todo := statusIDByName(t, s, "MS", "Todo")
	other := statusIDByName(t, s, "OT", "Todo")
	_, err := s.MoveStatus(t.Context(), "tester", todo, model.MoveInput{After: ptr(other)})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestMoveTaskTypeAfter(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedProject(t, s, "MT")
	ts, err := s.ListTaskTypes(t.Context(), "MT")
	if err != nil || len(ts) < 2 {
		t.Fatalf("types = %v, %v", ts, err)
	}
	first, last := ts[0], ts[len(ts)-1]
	if _, err := s.MoveTaskType(t.Context(), "tester", first.ID, model.MoveInput{After: ptr(last.ID)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTaskTypes(t.Context(), "MT")
	if err != nil {
		t.Fatal(err)
	}
	if got[len(got)-1].ID != first.ID || got[0].ID != ts[1].ID {
		t.Fatalf("order after move = %+v", got)
	}
}

func setPriority(t *testing.T, s *Store, id, p string) {
	t.Helper()
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, id), model.UpdateTaskInput{Priority: &p}); err != nil {
		t.Fatal(err)
	}
}

// subOrder keeps only the wanted IDs of order, so a test can assert the
// relative order inside one priority group.
func subOrder(order []string, keep ...string) []string {
	var out []string
	for _, id := range order {
		if slices.Contains(keep, id) {
			out = append(out, id)
		}
	}
	return out
}

func TestUpdateTaskPriorityChangeGoesToGroupEnd(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "PG", 4)
	setPriority(t, s, "PG-3", "P2")
	setPriority(t, s, "PG-2", "P2")
	// PG-1 has the lowest rank, yet it ends up after the rest of P2.
	setPriority(t, s, "PG-1", "P2")
	assertOrder(t, subOrder(taskOrder(t, s, "PG"), "PG-1", "PG-2", "PG-3"), "PG-3", "PG-2", "PG-1")
}

func TestUpdateTaskPriorityChangeToEmptyGroupKeepsRank(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "PE", 3)
	before := taskRanks(t, s, "PE")["PE-1"]
	setPriority(t, s, "PE-1", "P0")
	if got := taskRanks(t, s, "PE")["PE-1"]; got != before {
		t.Fatalf("rank = %q, want unchanged %q", got, before)
	}
}

func TestUpdateTaskClearPriorityGoesToNoPriorityEnd(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "PC", 3)
	setPriority(t, s, "PC-1", "P1")
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "PC-1"), model.UpdateTaskInput{ClearPriority: true}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "PC"), "PC-2", "PC-3", "PC-1")
}

func TestUpdateTaskPrioritySameValueKeepsRank(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "PS", 3)
	setPriority(t, s, "PS-1", "P2")
	setPriority(t, s, "PS-2", "P2")
	before := taskRanks(t, s, "PS")
	setPriority(t, s, "PS-1", "P2")
	after := taskRanks(t, s, "PS")
	if before["PS-1"] != after["PS-1"] {
		t.Fatalf("rank changed: %q -> %q", before["PS-1"], after["PS-1"])
	}
}

func TestUpdateTaskPriorityWithExplicitMoveUsesTheMove(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "PX", 3)
	setPriority(t, s, "PX-2", "P2")
	p := "P2"
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "PX-3"), model.UpdateTaskInput{Priority: &p, Before: ptr("PX-2")}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, taskOrder(t, s, "PX"), "PX-1", "PX-3", "PX-2")
}

func TestUpdateTaskPriorityChangeStaysBelowTheNextOtherGroupRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "PN", 4)
	setPriority(t, s, "PN-2", "P2")
	// PN-3 and PN-4 have no priority and rank after PN-2. PN-1 must sit
	// directly after PN-2, ahead of them.
	setPriority(t, s, "PN-1", "P2")
	assertOrder(t, taskOrder(t, s, "PN"), "PN-2", "PN-1", "PN-3", "PN-4")
}
