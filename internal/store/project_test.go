package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func mustProject(t *testing.T, s *Store, prefix string) *model.Project {
	t.Helper()
	p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: prefix, Name: prefix + " project"})
	if err != nil {
		t.Fatalf("CreateProject(%s): %v", prefix, err)
	}
	return p
}

func statusByName(t *testing.T, s *Store, prefix, name string) model.Status {
	t.Helper()
	list, err := s.ListStatuses(t.Context(), prefix)
	if err != nil {
		t.Fatalf("ListStatuses: %v", err)
	}
	for _, st := range list {
		if st.Name == name {
			return st
		}
	}
	t.Fatalf("status %q not found", name)
	return model.Status{}
}

func typeByName(t *testing.T, s *Store, prefix, name string) model.TaskType {
	t.Helper()
	list, err := s.ListTaskTypes(t.Context(), prefix)
	if err != nil {
		t.Fatalf("ListTaskTypes: %v", err)
	}
	for _, ty := range list {
		if ty.Name == name {
			return ty
		}
	}
	t.Fatalf("type %q not found", name)
	return model.TaskType{}
}

func TestCreateProjectDefaults(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	if p.NextTaskNumber != 1 {
		t.Errorf("NextTaskNumber = %d, want 1", p.NextTaskNumber)
	}
	if p.ArchivedAt != nil {
		t.Errorf("ArchivedAt = %v, want nil", p.ArchivedAt)
	}

	types, err := s.ListTaskTypes(t.Context(), "MOD")
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []string{"Goal", "Feature", "Task", "Step"}
	if len(types) != len(wantTypes) {
		t.Fatalf("got %d types, want %d", len(types), len(wantTypes))
	}
	for i, ty := range types {
		if ty.Name != wantTypes[i] {
			t.Errorf("type[%d] = %q, want %q", i, ty.Name, wantTypes[i])
		}
		if ty.IsDefault != (ty.Name == "Task") {
			t.Errorf("type %q IsDefault = %v", ty.Name, ty.IsDefault)
		}
		if i > 0 && types[i-1].Rank >= ty.Rank {
			t.Errorf("type ranks not increasing: %q then %q", types[i-1].Rank, ty.Rank)
		}
	}

	statuses, err := s.ListStatuses(t.Context(), "MOD")
	if err != nil {
		t.Fatal(err)
	}
	wantStatuses := []struct {
		name string
		cat  model.Category
	}{
		{"Backlog", model.CategoryBacklog},
		{"Todo", model.CategoryTodo},
		{"In Progress", model.CategoryInProgress},
		{"Waiting", model.CategoryWaiting},
		{"Done", model.CategoryDone},
		{"Canceled", model.CategoryCanceled},
	}
	if len(statuses) != len(wantStatuses) {
		t.Fatalf("got %d statuses, want %d", len(statuses), len(wantStatuses))
	}
	for i, st := range statuses {
		if st.Name != wantStatuses[i].name || st.Category != wantStatuses[i].cat {
			t.Errorf("status[%d] = %q/%q, want %q/%q", i, st.Name, st.Category, wantStatuses[i].name, wantStatuses[i].cat)
		}
		if st.IsDefault != (st.Name == "Backlog") {
			t.Errorf("status %q IsDefault = %v", st.Name, st.IsDefault)
		}
		if i > 0 && statuses[i-1].Rank >= st.Rank {
			t.Errorf("status ranks not increasing")
		}
	}

	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = 'project.created' AND project_id = ?`, p.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("project.created events = %d, err %v", n, err)
	}
}

func TestCreateProjectInvalidPrefix(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "mod", Name: "x"})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestCreateProjectDuplicatePrefix(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	_, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "MOD", Name: "again"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestGetProjectNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if _, err := s.GetProject(t.Context(), "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestUpdateProjectPrefix(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	np := "NEW"
	if _, err := s.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Prefix: &np}); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if _, err := s.GetProject(t.Context(), "NEW"); err != nil {
		t.Errorf("GetProject(NEW): %v", err)
	}
	if _, err := s.GetProject(t.Context(), "MOD"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProject(MOD) err = %v, want ErrNotFound", err)
	}
	bad := "bad"
	if _, err := s.UpdateProject(t.Context(), "tester", "NEW", model.UpdateProjectInput{Prefix: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid prefix err = %v, want ErrInvalid", err)
	}
	mustProject(t, s, "OTH")
	if _, err := s.UpdateProject(t.Context(), "tester", "NEW", model.UpdateProjectInput{Prefix: &[]string{"OTH"}[0]}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate prefix err = %v, want ErrConflict", err)
	}
}

func TestUpdateProjectArchive(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	yes, no := true, false
	p, err := s.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Archived: &yes})
	if err != nil || p.ArchivedAt == nil {
		t.Fatalf("archive: %v, %v", p, err)
	}
	list, err := s.ListProjects(t.Context(), false)
	if err != nil || len(list) != 0 {
		t.Errorf("ListProjects(false) = %d, %v; want 0", len(list), err)
	}
	list, err = s.ListProjects(t.Context(), true)
	if err != nil || len(list) != 1 {
		t.Errorf("ListProjects(true) = %d, %v; want 1", len(list), err)
	}
	p, err = s.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Archived: &no})
	if err != nil || p.ArchivedAt != nil {
		t.Fatalf("unarchive: %v, %v", p, err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = 'project.updated'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("project.updated events = %d, err %v", n, err)
	}
}

func TestDeleteStatusInUseRequiresReplacement(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	todo := statusByName(t, s, "MOD", "Todo")
	backlog := statusByName(t, s, "MOD", "Backlog")
	taskID := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t", Status: ptr("Todo")}).ID

	if err := s.DeleteStatus(t.Context(), "tester", todo.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("without replacement err = %v, want ErrConflict", err)
	}
	if err := s.DeleteStatus(t.Context(), "tester", todo.ID, &backlog.ID); err != nil {
		t.Fatalf("with replacement: %v", err)
	}
	var got string
	if err := s.DB().QueryRow(`SELECT status_id FROM tasks WHERE id = ?`, taskID).Scan(&got); err != nil || got != backlog.ID {
		t.Errorf("task status = %q, err %v; want %q", got, err, backlog.ID)
	}
	if err := s.DeleteStatus(t.Context(), "tester", todo.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestDeleteLastDoneStatusRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	done := statusByName(t, s, "MOD", "Done")
	if err := s.DeleteStatus(t.Context(), "tester", done.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	canceled := statusByName(t, s, "MOD", "Canceled")
	cat := model.CategoryTodo
	if _, err := s.UpdateStatus(t.Context(), "tester", canceled.ID, model.UpdateStatusInput{Category: &cat}); !errors.Is(err, ErrConflict) {
		t.Errorf("recategorize last canceled err = %v, want ErrConflict", err)
	}
	// With a second done status the first can go.
	if _, err := s.CreateStatus(t.Context(), "tester", "MOD", model.CreateStatusInput{Name: "Shipped", Category: model.CategoryDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteStatus(t.Context(), "tester", done.ID, nil); err != nil {
		t.Errorf("delete with another done: %v", err)
	}
}

func TestDeleteDefaultStatusRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	backlog := statusByName(t, s, "MOD", "Backlog")
	if err := s.DeleteStatus(t.Context(), "tester", backlog.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestReplaceWithFromOtherProjectRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustProject(t, s, "OTH")
	todo := statusByName(t, s, "MOD", "Todo")
	otherBacklog := statusByName(t, s, "OTH", "Backlog")
	if err := s.DeleteStatus(t.Context(), "tester", todo.ID, &otherBacklog.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("status other project err = %v, want ErrInvalid", err)
	}
	if err := s.DeleteStatus(t.Context(), "tester", todo.ID, &todo.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("status self err = %v, want ErrInvalid", err)
	}
	step := typeByName(t, s, "MOD", "Step")
	otherTask := typeByName(t, s, "OTH", "Task")
	if err := s.DeleteTaskType(t.Context(), "tester", step.ID, &otherTask.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("type other project err = %v, want ErrInvalid", err)
	}
	if err := s.DeleteTaskType(t.Context(), "tester", step.ID, &step.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("type self err = %v, want ErrInvalid", err)
	}
}

func TestDeleteTypeInUseRequiresReplacement(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	step := typeByName(t, s, "MOD", "Step")
	task := typeByName(t, s, "MOD", "Task")
	taskID := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t", Type: ptr("Step")}).ID

	if err := s.DeleteTaskType(t.Context(), "tester", step.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("without replacement err = %v, want ErrConflict", err)
	}
	if err := s.DeleteTaskType(t.Context(), "tester", step.ID, &task.ID); err != nil {
		t.Fatalf("with replacement: %v", err)
	}
	var got string
	if err := s.DB().QueryRow(`SELECT type_id FROM tasks WHERE id = ?`, taskID).Scan(&got); err != nil || got != task.ID {
		t.Errorf("task type = %q, err %v; want %q", got, err, task.ID)
	}
	if err := s.DeleteTaskType(t.Context(), "tester", task.ID, nil); !errors.Is(err, ErrConflict) {
		t.Errorf("delete default type err = %v, want ErrConflict", err)
	}
}

func TestSetDefaultTypeMovesFlag(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	feature := typeByName(t, s, "MOD", "Feature")
	yes, no := true, false
	if _, err := s.UpdateTaskType(t.Context(), "tester", feature.ID, model.UpdateTypeInput{IsDefault: &yes}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListTaskTypes(t.Context(), "MOD")
	n := 0
	for _, ty := range list {
		if ty.IsDefault {
			n++
			if ty.ID != feature.ID {
				t.Errorf("default = %q, want Feature", ty.Name)
			}
		}
	}
	if n != 1 {
		t.Errorf("default count = %d, want 1", n)
	}
	if _, err := s.UpdateTaskType(t.Context(), "tester", feature.ID, model.UpdateTypeInput{IsDefault: &no}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unset default err = %v, want ErrInvalid", err)
	}
	created, err := s.CreateTaskType(t.Context(), "tester", "MOD", model.CreateTypeInput{Name: "Bug", IsDefault: true})
	if err != nil || !created.IsDefault {
		t.Fatalf("create default type: %v, %v", created, err)
	}
	list, _ = s.ListTaskTypes(t.Context(), "MOD")
	n = 0
	for _, ty := range list {
		if ty.IsDefault {
			n++
		}
	}
	if n != 1 {
		t.Errorf("default count after create = %d, want 1", n)
	}
	if _, err := s.CreateTaskType(t.Context(), "tester", "MOD", model.CreateTypeInput{Name: "bug"}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate name err = %v, want ErrConflict", err)
	}
}

func TestSetDefaultStatusMovesFlag(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	todo := statusByName(t, s, "MOD", "Todo")
	yes, no := true, false
	if _, err := s.UpdateStatus(t.Context(), "tester", todo.ID, model.UpdateStatusInput{IsDefault: &yes}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListStatuses(t.Context(), "MOD")
	n := 0
	for _, st := range list {
		if st.IsDefault {
			n++
			if st.ID != todo.ID {
				t.Errorf("default = %q, want Todo", st.Name)
			}
		}
	}
	if n != 1 {
		t.Errorf("default count = %d, want 1", n)
	}
	if _, err := s.UpdateStatus(t.Context(), "tester", todo.ID, model.UpdateStatusInput{IsDefault: &no}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unset default err = %v, want ErrInvalid", err)
	}
	bad := model.Category("bogus")
	if _, err := s.UpdateStatus(t.Context(), "tester", todo.ID, model.UpdateStatusInput{Category: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad category err = %v, want ErrInvalid", err)
	}
}

func TestResolvers(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	err := s.readTx(t.Context(), func(tx *sql.Tx) error {
		if got, err := resolveType(tx, p.ID, "feature"); err != nil || got.Name != "Feature" {
			t.Errorf("resolveType = %v, %v", got, err)
		}
		if _, err := resolveType(tx, p.ID, "nope"); !errors.Is(err, ErrInvalid) {
			t.Errorf("resolveType missing err = %v", err)
		}
		if got, err := resolveStatus(tx, p.ID, "in progress"); err != nil || got.Name != "In Progress" {
			t.Errorf("resolveStatus = %v, %v", got, err)
		}
		if _, err := resolveStatus(tx, p.ID, "nope"); !errors.Is(err, ErrInvalid) {
			t.Errorf("resolveStatus missing err = %v", err)
		}
		if _, err := resolveMilestone(tx, p.ID, "v1"); !errors.Is(err, ErrInvalid) {
			t.Errorf("resolveMilestone missing err = %v", err)
		}
		if got, err := defaultType(tx, p.ID); err != nil || got.Name != "Task" {
			t.Errorf("defaultType = %v, %v", got, err)
		}
		if got, err := defaultStatus(tx, p.ID); err != nil || got.Name != "Backlog" {
			t.Errorf("defaultStatus = %v, %v", got, err)
		}
		if got, err := projectByPrefix(tx, "MOD"); err != nil || got.ID != p.ID {
			t.Errorf("projectByPrefix = %v, %v", got, err)
		}
		if _, err := projectByPrefix(tx, "NOPE"); !errors.Is(err, ErrNotFound) {
			t.Errorf("projectByPrefix missing err = %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteStatusReassignRecomputesCompletedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	todo := statusByName(t, s, "MOD", "Todo")
	done := statusByName(t, s, "MOD", "Done")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t", Status: ptr("Todo")})
	if task.CompletedAt != nil {
		t.Fatalf("precondition: completed_at = %v", task.CompletedAt)
	}
	if err := s.DeleteStatus(t.Context(), "tester", todo.ID, &done.ID); err != nil {
		t.Fatalf("DeleteStatus: %v", err)
	}
	var c sql.NullString
	if err := s.DB().QueryRow(`SELECT completed_at FROM tasks WHERE id = ?`, task.ID).Scan(&c); err != nil {
		t.Fatal(err)
	}
	if !c.Valid {
		t.Error("completed_at is NULL, want set after moving to a done status")
	}
}

func TestDeleteStatusReassignClearsCompletedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	shipped, err := s.CreateStatus(t.Context(), "tester", "MOD", model.CreateStatusInput{Name: "Shipped", Category: model.CategoryDone})
	if err != nil {
		t.Fatalf("CreateStatus: %v", err)
	}
	todo := statusByName(t, s, "MOD", "Todo")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t", Status: ptr("Shipped")})
	if err := s.DeleteStatus(t.Context(), "tester", shipped.ID, &todo.ID); err != nil {
		t.Fatalf("DeleteStatus: %v", err)
	}
	var c sql.NullString
	if err := s.DB().QueryRow(`SELECT completed_at FROM tasks WHERE id = ?`, task.ID).Scan(&c); err != nil {
		t.Fatal(err)
	}
	if c.Valid {
		t.Errorf("completed_at = %q, want NULL after moving to an open status", c.String)
	}
}

func completedAtValid(t *testing.T, s *Store, taskID string) bool {
	t.Helper()
	var c sql.NullString
	if err := s.DB().QueryRow(`SELECT completed_at FROM tasks WHERE id = ?`, taskID).Scan(&c); err != nil {
		t.Fatal(err)
	}
	return c.Valid
}

func TestUpdateStatusCategoryChangeRecomputesCompletedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	review, err := s.CreateStatus(t.Context(), "tester", "MOD", model.CreateStatusInput{Name: "Review", Category: model.CategoryInProgress})
	if err != nil {
		t.Fatalf("CreateStatus: %v", err)
	}
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "t", Status: ptr("Review")})
	if completedAtValid(t, s, task.ID) {
		t.Fatal("precondition: completed_at set for an in_progress status")
	}

	done := model.CategoryDone
	if _, err := s.UpdateStatus(t.Context(), "tester", review.ID, model.UpdateStatusInput{Category: &done}); err != nil {
		t.Fatalf("UpdateStatus to done: %v", err)
	}
	if !completedAtValid(t, s, task.ID) {
		t.Error("completed_at is NULL, want set after the status became done")
	}

	todo := model.CategoryTodo
	if _, err := s.UpdateStatus(t.Context(), "tester", review.ID, model.UpdateStatusInput{Category: &todo}); err != nil {
		t.Fatalf("UpdateStatus to todo: %v", err)
	}
	if completedAtValid(t, s, task.ID) {
		t.Error("completed_at is set, want NULL after the status became todo")
	}
}

// reassignEvents returns the task.updated payloads written for the given tasks,
// keyed by task ID.
func reassignEvents(t *testing.T, s *Store, taskIDs ...string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, id := range taskIDs {
		rows, err := s.DB().Query(`SELECT payload FROM events WHERE type = 'task.updated' AND task_id = ? ORDER BY id`, id)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				t.Fatal(err)
			}
			out[id] = append(out[id], p)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestDeleteStatusReassignRecordsActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	todo := statusByName(t, s, "MOD", "Todo")
	backlog := statusByName(t, s, "MOD", "Backlog")
	a := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a", Status: ptr("Todo")})
	b := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b", Status: ptr("Todo")})
	untouched := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c"})
	if err := s.DeleteStatus(t.Context(), "agent-x", todo.ID, &backlog.ID); err != nil {
		t.Fatalf("DeleteStatus: %v", err)
	}
	for _, task := range []*model.Task{a, b} {
		acts := activityRows(t, s, task.DisplayID)
		last := acts[len(acts)-1]
		if last.Field != "status" || last.Actor != "agent-x" || strVal(last.OldValue) != "Todo" || strVal(last.NewValue) != "Backlog" {
			t.Errorf("%s activity = %+v, want status Todo -> Backlog by agent-x", task.DisplayID, last)
		}
	}
	if acts := activityRows(t, s, untouched.DisplayID); len(acts) != 1 {
		t.Errorf("untouched task activity = %+v, want only created", acts)
	}
	got := reassignEvents(t, s, a.ID, b.ID, untouched.ID)
	for _, task := range []*model.Task{a, b} {
		want := `{"display_id":"` + task.DisplayID + `","fields":["status"]}`
		if len(got[task.ID]) != 1 || got[task.ID][0] != want {
			t.Errorf("%s task.updated = %v, want [%s]", task.DisplayID, got[task.ID], want)
		}
	}
	if len(got[untouched.ID]) != 0 {
		t.Errorf("untouched task events = %v, want none", got[untouched.ID])
	}
}

func TestDeleteTaskTypeReassignRecordsActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	step := typeByName(t, s, "MOD", "Step")
	feature := typeByName(t, s, "MOD", "Feature")
	a := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a", Type: ptr("Step")})
	if err := s.DeleteTaskType(t.Context(), "agent-x", step.ID, &feature.ID); err != nil {
		t.Fatalf("DeleteTaskType: %v", err)
	}
	acts := activityRows(t, s, a.DisplayID)
	last := acts[len(acts)-1]
	if last.Field != "type" || last.Actor != "agent-x" || strVal(last.OldValue) != "Step" || strVal(last.NewValue) != "Feature" {
		t.Errorf("activity = %+v, want type Step -> Feature by agent-x", last)
	}
	got := reassignEvents(t, s, a.ID)
	want := `{"display_id":"MOD-1","fields":["type"]}`
	if len(got[a.ID]) != 1 || got[a.ID][0] != want {
		t.Errorf("task.updated = %v, want [%s]", got[a.ID], want)
	}
}

func TestListProjectSummariesCountsOpenTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "AA", 0)
	seedTasks(t, s, "BB", 0)
	mustTask(t, s, "AA", model.CreateTaskInput{Title: "open"})
	mustTask(t, s, "AA", model.CreateTaskInput{Title: "done", Status: ptr("Done")})
	mustTask(t, s, "AA", model.CreateTaskInput{Title: "canceled", Status: ptr("Canceled")})
	got, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Prefix != "AA" || got[1].Prefix != "BB" {
		t.Fatalf("summaries = %+v", got)
	}
	if got[0].OpenTaskCount != 1 || got[1].OpenTaskCount != 0 {
		t.Fatalf("open counts = %d, %d, want 1, 0", got[0].OpenTaskCount, got[1].OpenTaskCount)
	}
}

func TestListProjectSummariesCountsPendingSuggestions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "AA", 0)
	seedTasks(t, s, "BB", 0)
	// Two tasks make the open-task join fan out, which must not inflate the count.
	mustTask(t, s, "AA", model.CreateTaskInput{Title: "one"})
	mustTask(t, s, "AA", model.CreateTaskInput{Title: "two"})
	a, err := s.CreateRefineAnalysis(t.Context(), "o", "AA", model.AnalysisManual, "claude", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishRefineAnalysis(t.Context(), a.ID, 0, 0, []RefineSuggestionDraft{{Text: "x"}, {Text: "y"}, {Text: "z"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRefineAnalysis(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRefineSuggestion(t.Context(), got.Suggestions[0].ID, model.UpdateRefineSuggestionInput{Status: ptr(model.SuggestionApproved)}); err != nil {
		t.Fatal(err)
	}
	sums, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if sums[0].PendingSuggestionCount != 2 || sums[1].PendingSuggestionCount != 0 {
		t.Fatalf("pending counts = %d, %d, want 2, 0", sums[0].PendingSuggestionCount, sums[1].PendingSuggestionCount)
	}
}

func TestProjectRepoPathRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	dir := t.TempDir()
	p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{
		Prefix: "RPR", Name: "repo", RepoPath: ptr(dir), RefineLanguage: ptr("English"),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(t.Context(), "RPR")
	if err != nil {
		t.Fatal(err)
	}
	if got.RepoPath == nil || *got.RepoPath != dir || got.RefineLanguage == nil || *got.RefineLanguage != "English" {
		t.Fatalf("got repo_path=%v refine_language=%v", got.RepoPath, got.RefineLanguage)
	}
	if p.RepoPath == nil || *p.RepoPath != dir {
		t.Fatalf("create result lost repo_path: %v", p.RepoPath)
	}

	// An unrelated update keeps both values.
	if got, err = s.UpdateProject(t.Context(), "tester", "RPR", model.UpdateProjectInput{Name: ptr("renamed")}); err != nil {
		t.Fatal(err)
	}
	if got.RepoPath == nil || got.RefineLanguage == nil {
		t.Fatal("unrelated update cleared the refine fields")
	}

	got, err = s.UpdateProject(t.Context(), "tester", "RPR", model.UpdateProjectInput{RepoPath: ptr(""), RefineLanguage: ptr("")})
	if err != nil {
		t.Fatal(err)
	}
	if got.RepoPath != nil || got.RefineLanguage != nil {
		t.Fatalf("empty string should clear: repo_path=%v refine_language=%v", got.RepoPath, got.RefineLanguage)
	}

	// An empty string on create means null as well.
	p, err = s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "RPE", Name: "e", RepoPath: ptr("")})
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath != nil {
		t.Fatalf("empty repo_path on create = %v, want nil", p.RepoPath)
	}
}

func TestProjectRepoPathValidation(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"relative":     "repo",
		"missing":      filepath.Join(t.TempDir(), "nope"),
		"regular file": file,
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			_, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "RPV", Name: "v", RepoPath: ptr(path)})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("create: err = %v, want ErrInvalid", err)
			}
			mustProject(t, s, "RPW")
			_, err = s.UpdateProject(t.Context(), "tester", "RPW", model.UpdateProjectInput{RepoPath: ptr(path)})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("update: err = %v, want ErrInvalid", err)
			}
			if err != nil && !strings.Contains(err.Error(), path) {
				t.Fatalf("error %q does not name the path", err)
			}
		})
	}
}

func TestProjectRefineAutoApplyDefaultsOn(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if !p.RefineAutoApply {
		t.Fatal("RefineAutoApply = false, want true by default")
	}
	off, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "B", RefineAutoApply: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if off.RefineAutoApply {
		t.Fatal("RefineAutoApply = true, want false when created with false")
	}
}

func TestUpdateProjectRefineAutoApply(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineAutoApply: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if p.RefineAutoApply {
		t.Fatal("RefineAutoApply = true after setting false")
	}
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Name: ptr("Renamed")}); err != nil {
		t.Fatal(err)
	}
	if p.RefineAutoApply {
		t.Fatal("an update without the field must keep false")
	}
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineAutoApply: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if !p.RefineAutoApply {
		t.Fatal("RefineAutoApply = false after setting true")
	}
}

func TestProjectRefineAutoStartDefaultsOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.RefineAutoStart {
		t.Fatal("RefineAutoStart = true, want false by default")
	}
	on, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{
		Prefix: "BBB", Name: "B", RepoPath: ptr(t.TempDir()), RefineAutoStart: ptr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !on.RefineAutoStart {
		t.Fatal("RefineAutoStart = false, want true when created with true")
	}
	if p, err = s.UpdateProject(t.Context(), "tester", "BBB", model.UpdateProjectInput{Name: ptr("Renamed")}); err != nil {
		t.Fatal(err)
	}
	if !p.RefineAutoStart {
		t.Fatal("an update without the field must keep true")
	}
}

func TestProjectRefineAutoStartNeedsRepoPath(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "AAA", Name: "A", RefineAutoStart: ptr(true)})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("create: err = %v, want ErrInvalid", err)
	}
	mustProject(t, s, "BBB")
	_, err = s.UpdateProject(t.Context(), "tester", "BBB", model.UpdateProjectInput{RefineAutoStart: ptr(true)})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("update: err = %v, want ErrInvalid", err)
	}
	// Setting both in one update is fine.
	if _, err = s.UpdateProject(t.Context(), "tester", "BBB", model.UpdateProjectInput{
		RepoPath: ptr(t.TempDir()), RefineAutoStart: ptr(true),
	}); err != nil {
		t.Fatalf("update with path and flag: %v", err)
	}
}

func TestClearRepoPathWithAutoStartRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{
		Prefix: "AAA", Name: "A", RepoPath: ptr(t.TempDir()), RefineAutoStart: ptr(true),
	}); err != nil {
		t.Fatal(err)
	}
	_, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RepoPath: ptr("")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("clear path: err = %v, want ErrInvalid", err)
	}
	// Turning the flag off in the same update allows clearing.
	if _, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{
		RepoPath: ptr(""), RefineAutoStart: ptr(false),
	}); err != nil {
		t.Fatalf("clear path with flag off: %v", err)
	}
}

func TestProjectAgentLocalFilesDefault(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	want := []string{"CLAUDE.local.md", ".claude/settings.local.json"}
	if !slices.Equal(p.AgentLocalFiles, want) {
		t.Fatalf("AgentLocalFiles = %v, want %v", p.AgentLocalFiles, want)
	}
}

func TestProjectAgentLocalFilesReplaceAndClear(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AgentLocalFiles: &[]string{"a.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AgentLocalFiles, []string{"a.md"}) {
		t.Fatalf("AgentLocalFiles = %v", p.AgentLocalFiles)
	}
	name := "Renamed"
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AgentLocalFiles, []string{"a.md"}) {
		t.Fatalf("omitted field changed the list: %v", p.AgentLocalFiles)
	}
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AgentLocalFiles: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	if p.AgentLocalFiles == nil || len(p.AgentLocalFiles) != 0 {
		t.Fatalf("AgentLocalFiles = %#v, want empty non-nil", p.AgentLocalFiles)
	}
	got, err := s.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentLocalFiles == nil || len(got.AgentLocalFiles) != 0 {
		t.Fatalf("stored AgentLocalFiles = %#v, want empty non-nil", got.AgentLocalFiles)
	}
}

func TestProjectAgentLocalFilesInvalid(t *testing.T) {
	t.Parallel()
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("f%d.md", i)
	}
	cases := map[string][]string{
		"empty":      {""},
		"blank":      {"  "},
		"absolute":   {"/etc/x"},
		"parent":     {"../x"},
		"inner dots": {"a/../b"},
		"recursive":  {"**/x"},
		"malformed":  {"[a"},
		"too many":   many,
	}
	for name, list := range cases {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			mustProject(t, s, "AAA")
			_, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AgentLocalFiles: &list})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("update err = %v, want ErrInvalid", err)
			}
			_, err = s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "B", AgentLocalFiles: &list})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("create err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestProjectAgentLocalFilesTrimsAndDedups(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "AAA", Name: "A", AgentLocalFiles: &[]string{" a ", " a"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AgentLocalFiles, []string{"a"}) {
		t.Fatalf("AgentLocalFiles = %v, want [a]", p.AgentLocalFiles)
	}
}

func TestProjectRefineAutoBackend(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.RefineAutoBackend != "" {
		t.Fatalf("RefineAutoBackend = %q, want empty (follow the server default)", p.RefineAutoBackend)
	}
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineAutoBackend: ptr(model.RefineBackendCodex)})
	if err != nil || p.RefineAutoBackend != model.RefineBackendCodex {
		t.Fatalf("update = %+v, %v; want codex", p, err)
	}
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Name: ptr("Renamed")}); err != nil || p.RefineAutoBackend != model.RefineBackendCodex {
		t.Fatalf("an update without the field must keep codex, got %+v, %v", p, err)
	}
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineAutoBackend: ptr("")}); err != nil || p.RefineAutoBackend != "" {
		t.Fatalf("empty must clear, got %+v, %v", p, err)
	}
	if _, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineAutoBackend: ptr("gemini")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown backend: err = %v, want ErrInvalid", err)
	}
	c, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "B", RefineAutoBackend: ptr(model.RefineBackendClaude)})
	if err != nil || c.RefineAutoBackend != model.RefineBackendClaude {
		t.Fatalf("create = %+v, %v; want claude", c, err)
	}
}

func TestProjectRefineInstructions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.RefineInstructions != "" {
		t.Fatalf("default RefineInstructions = %q, want empty", p.RefineInstructions)
	}
	text := "  Never ask about the test framework.\n"
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineInstructions: &text})
	if err != nil {
		t.Fatal(err)
	}
	if p.RefineInstructions != "Never ask about the test framework." {
		t.Fatalf("RefineInstructions = %q, want the trimmed text", p.RefineInstructions)
	}
	desc := "d"
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Description: &desc}); err != nil {
		t.Fatal(err)
	}
	if p.RefineInstructions == "" {
		t.Fatal("omitted field cleared the instructions")
	}
	empty := ""
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineInstructions: &empty}); err != nil {
		t.Fatal(err)
	}
	if p.RefineInstructions != "" {
		t.Fatalf("RefineInstructions = %q, want cleared", p.RefineInstructions)
	}
}

func TestProjectRefineInstructionsTooLong(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	long := strings.Repeat("a", model.MaxRefineInstructions+1)
	_, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineInstructions: &long})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	_, err = s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "b", RefineInstructions: &long})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("create err = %v, want ErrInvalid", err)
	}
}

func TestProjectLaunchTemplate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.LaunchTemplate != "" {
		t.Fatalf("default LaunchTemplate = %q, want empty", p.LaunchTemplate)
	}
	text := "  Work on {id}: {title}\n"
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{LaunchTemplate: &text})
	if err != nil {
		t.Fatal(err)
	}
	if p.LaunchTemplate != "Work on {id}: {title}" {
		t.Fatalf("LaunchTemplate = %q, want the trimmed text", p.LaunchTemplate)
	}
	desc := "d"
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Description: &desc}); err != nil {
		t.Fatal(err)
	}
	if p.LaunchTemplate == "" {
		t.Fatal("omitted field cleared the template")
	}
	empty := ""
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{LaunchTemplate: &empty}); err != nil {
		t.Fatal(err)
	}
	if p.LaunchTemplate != "" {
		t.Fatalf("LaunchTemplate = %q, want cleared", p.LaunchTemplate)
	}
}

func TestProjectLaunchTemplateTooLong(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	long := strings.Repeat("a", model.MaxLaunchTemplate+1)
	_, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{LaunchTemplate: &long})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	_, err = s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "b", LaunchTemplate: &long})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("create err = %v, want ErrInvalid", err)
	}
}

func TestProjectInstructionPathsReplaceAndClear(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.InstructionPaths == nil || len(p.InstructionPaths) != 0 {
		t.Fatalf("new project InstructionPaths = %#v, want empty", p.InstructionPaths)
	}
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{InstructionPaths: &[]string{" docs/** ", "docs/**", "X.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.InstructionPaths, []string{"docs/**", "X.md"}) {
		t.Fatalf("InstructionPaths = %v", p.InstructionPaths)
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{InstructionPaths: &[]string{"/abs"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("absolute pattern: err = %v, want ErrInvalid", err)
	}
	p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{InstructionPaths: &[]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if p.InstructionPaths == nil || len(p.InstructionPaths) != 0 {
		t.Fatalf("cleared InstructionPaths = %#v", p.InstructionPaths)
	}
}

func TestProjectAutoMergeDefaultsAndUpdate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.AutoMerge != model.AutoMergeOff || p.AutoMergeCheckCommand != "" {
		t.Fatalf("defaults = %q, %q", p.AutoMerge, p.AutoMergeCheckCommand)
	}
	mode, cmd := model.AutoMergeDocsTests, "  make ci && make web-e2e "
	p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMerge: &mode, AutoMergeCheckCommand: &cmd})
	if err != nil {
		t.Fatal(err)
	}
	if p.AutoMerge != model.AutoMergeDocsTests || p.AutoMergeCheckCommand != "make ci && make web-e2e" {
		t.Fatalf("updated = %q, %q", p.AutoMerge, p.AutoMergeCheckCommand)
	}
	// Other updates keep the settings.
	name := "Renamed"
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if p.AutoMerge != model.AutoMergeDocsTests {
		t.Fatalf("AutoMerge lost: %q", p.AutoMerge)
	}
	// Empty resets to off.
	empty := ""
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMerge: &empty}); err != nil || p.AutoMerge != model.AutoMergeOff {
		t.Fatalf("empty: %v, %q", err, p.AutoMerge)
	}
	code := model.AutoMergeCode
	if p, err = s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMerge: &code}); err != nil || p.AutoMerge != model.AutoMergeCode {
		t.Fatalf("code: %v, %q", err, p.AutoMerge)
	}
	bad := "everything"
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMerge: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad mode: err = %v, want ErrInvalid", err)
	}
}

func TestProjectAutoCloseMergedRoundTrips(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if p := mustProject(t, s, "AAA"); p.AutoCloseMerged {
		t.Fatal("auto close should start off")
	}
	on, name := true, "Renamed"
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoCloseMerged: &on}); err != nil || !p.AutoCloseMerged {
		t.Fatalf("update: %v, %+v", err, p)
	}
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Name: &name}); err != nil || !p.AutoCloseMerged {
		t.Fatalf("an unrelated update: %v, %+v", err, p)
	}
	if p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "B", AutoCloseMerged: &on}); err != nil || !p.AutoCloseMerged {
		t.Fatalf("create: %v, %+v", err, p)
	}
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	if p, err := dst.GetProject(t.Context(), "AAA"); err != nil || !p.AutoCloseMerged {
		t.Fatalf("imported: %v, %+v", err, p)
	}
}

func TestCreateProjectAutoMerge(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mode, cmd := model.AutoMergeDocsTests, "make ci"
	p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "AAA", Name: "A", AutoMerge: &mode, AutoMergeCheckCommand: &cmd})
	if err != nil {
		t.Fatal(err)
	}
	if p.AutoMerge != model.AutoMergeDocsTests || p.AutoMergeCheckCommand != "make ci" {
		t.Fatalf("created = %q, %q", p.AutoMerge, p.AutoMergeCheckCommand)
	}
	bad := "bogus"
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "B", AutoMerge: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bogus: err = %v, want ErrInvalid", err)
	}
}

func TestProjectAutoMergeCheckSource(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "AAA")
	if p.AutoMergeCheckSource != model.CheckSourceCommand {
		t.Fatalf("default = %q", p.AutoMergeCheckSource)
	}
	ci, command, local, bad, empty := model.CheckSourceGitHubCI, model.CheckSourceCommand, model.IntegrationLocalMerge, "bogus", ""

	// github_ci is for pull request projects only.
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMergeCheckSource: &ci}); err != nil || p.AutoMergeCheckSource != model.CheckSourceGitHubCI {
		t.Fatalf("github_ci on a pr project: %v, %q", err, p.AutoMergeCheckSource)
	}
	// An unrelated update keeps it.
	name := "Renamed"
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Name: &name}); err != nil || p.AutoMergeCheckSource != model.CheckSourceGitHubCI {
		t.Fatalf("kept: %v, %q", err, p.AutoMergeCheckSource)
	}
	// The integration cannot leave pr while github_ci is chosen, in one update or two.
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Integration: &local}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("local-merge with github_ci: err = %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Integration: &local, AutoMergeCheckSource: &ci}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("local-merge and github_ci together: err = %v, want ErrInvalid", err)
	}
	// Both in one update is fine once the source goes back.
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Integration: &local, AutoMergeCheckSource: &command}); err != nil || p.Integration != model.IntegrationLocalMerge || p.AutoMergeCheckSource != model.CheckSourceCommand {
		t.Fatalf("local-merge with command: %v, %+v", err, p)
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMergeCheckSource: &ci}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("github_ci on a local-merge project: err = %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMergeCheckSource: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bogus: err = %v, want ErrInvalid", err)
	}
	// Empty means the default.
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMergeCheckSource: &empty}); err != nil || p.AutoMergeCheckSource != model.CheckSourceCommand {
		t.Fatalf("empty: %v, %q", err, p.AutoMergeCheckSource)
	}
}

func TestCreateProjectAutoMergeCheckSource(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ci, local := model.CheckSourceGitHubCI, model.IntegrationLocalMerge
	p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "AAA", Name: "A", AutoMergeCheckSource: &ci})
	if err != nil || p.AutoMergeCheckSource != model.CheckSourceGitHubCI {
		t.Fatalf("created: %v, %+v", err, p)
	}
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "BBB", Name: "B", Integration: &local, AutoMergeCheckSource: &ci}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("github_ci with local-merge: err = %v, want ErrInvalid", err)
	}
}
