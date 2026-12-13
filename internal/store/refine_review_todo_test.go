package store

import (
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// reviewSetup returns an auto-applied, unreviewed refinement on a backlog task.
func reviewSetup(t *testing.T, s *Store, prefix string) (model.DisplayID, *model.Refinement) {
	t.Helper()
	id := autoSetup(t, s, prefix, ptr("some body"))
	return id, succeededRefinement(t, s, id)
}

func statusOf(t *testing.T, s *Store, id model.DisplayID) string {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.StatusName
}

func TestReviewRefinementMovesBacklogToTodo(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id, r := reviewSetup(t, s, "AUT")
	before := eventCount(t, s, "task.updated")
	task, err := s.ReviewRefinement(t.Context(), "owner", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.StatusName != "Todo" {
		t.Errorf("status = %q, want Todo", task.StatusName)
	}
	if got := eventCount(t, s, "task.updated"); got != before+1 {
		t.Errorf("task.updated events = %d, want %d", got, before+1)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, a := range d.Activity {
		if a.Field == "status" && a.Actor == "owner" && strVal(a.OldValue) == "Backlog" && strVal(a.NewValue) == "Todo" {
			found = true
		}
	}
	if !found {
		t.Errorf("no Backlog -> Todo activity by owner: %+v", d.Activity)
	}
}

func TestReviewRefinementKeepsStatusWhenOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id, r := reviewSetup(t, s, "AUT")
	if _, err := s.UpdateProject(t.Context(), "o", "AUT", model.UpdateProjectInput{RefineReviewToTodo: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewRefinement(t.Context(), "owner", id, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(t, s, id); got != "Backlog" {
		t.Errorf("status = %q, want Backlog", got)
	}
}

func TestReviewRefinementLeavesNonBacklogAlone(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"Todo", "In Progress", "Waiting", "Done", "Canceled"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			s := newTestStore(t)
			id, r := reviewSetup(t, s, "AUT")
			mustUpdate(t, s, id.String(), model.UpdateTaskInput{Status: ptr(status)})
			if _, err := s.ReviewRefinement(t.Context(), "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
			if got := statusOf(t, s, id); got != status {
				t.Errorf("status = %q, want %q", got, status)
			}
		})
	}
}

func TestReviewRefinementWithoutTodoStatusOnlyReviews(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id, r := reviewSetup(t, s, "AUT")
	// DeleteStatus refuses to drop the last status of a category, so demote it.
	if _, err := s.DB().Exec(`UPDATE statuses SET category = 'backlog' WHERE category = 'todo'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewRefinement(t.Context(), "owner", id, r.ID); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Backlog" || d.Refinements[0].ReviewedAt == nil {
		t.Errorf("status %q reviewed %v", d.StatusName, d.Refinements[0].ReviewedAt)
	}
}

func TestProjectRefineReviewToTodo(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	if !p.RefineReviewToTodo {
		t.Error("default should be on")
	}
	p, err := s.UpdateProject(t.Context(), "o", "MOD", model.UpdateProjectInput{RefineReviewToTodo: ptr(false)})
	if err != nil || p.RefineReviewToTodo {
		t.Fatalf("off: %+v, %v", p, err)
	}
	p, err = s.UpdateProject(t.Context(), "o", "MOD", model.UpdateProjectInput{Name: ptr("renamed")})
	if err != nil || p.RefineReviewToTodo {
		t.Errorf("omitted must leave it off: %+v, %v", p, err)
	}
	q, err := s.CreateProject(t.Context(), "o", model.CreateProjectInput{Prefix: "NEW", Name: "n", RefineReviewToTodo: ptr(false)})
	if err != nil || q.RefineReviewToTodo {
		t.Errorf("create off: %+v, %v", q, err)
	}
}

func TestExportImportCarriesRefineReviewToTodo(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "OFF", Name: "off", RefineReviewToTodo: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "ONN", Name: "on"}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	for prefix, want := range map[string]bool{"OFF": false, "ONN": true} {
		p, err := dst.GetProject(t.Context(), prefix)
		if err != nil {
			t.Fatal(err)
		}
		if p.RefineReviewToTodo != want {
			t.Errorf("%s: refine_review_to_todo = %v, want %v", prefix, p.RefineReviewToTodo, want)
		}
	}
}
