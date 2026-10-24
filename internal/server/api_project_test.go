package server_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
)

func apiStatus(t *testing.T, err error) int {
	t.Helper()
	var ae *client.APIError
	if !errors.As(err, &ae) {
		t.Fatalf("not an APIError: %v", err)
	}
	return ae.Status
}

func TestCreateAndGetProject(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	p, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Prefix != "MOD" {
		t.Errorf("prefix = %q", p.Prefix)
	}
	got, err := c.GetProject(ctx, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != p.ID {
		t.Errorf("id mismatch")
	}
	list, err := c.ListProjects(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	name := "Renamed"
	up, err := c.UpdateProject(ctx, "MOD", model.UpdateProjectInput{Name: &name})
	if err != nil || up.Name != name {
		t.Fatalf("update = %+v, %v", up, err)
	}
}

func TestCreateProjectInvalidPrefixIs422(t *testing.T) {
	_, c := newTestServer(t)
	_, err := c.CreateProject(context.Background(), model.CreateProjectInput{Prefix: "bad", Name: "x"})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Errorf("status = %d", got)
	}
}

func TestUnknownProjectIs404(t *testing.T) {
	_, c := newTestServer(t)
	_, err := c.GetProject(context.Background(), "NOPE")
	if got := apiStatus(t, err); got != http.StatusNotFound {
		t.Errorf("status = %d", got)
	}
}

func TestDuplicateProjectIs409(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	in := model.CreateProjectInput{Prefix: "DUP", Name: "x"}
	if _, err := c.CreateProject(ctx, in); err != nil {
		t.Fatal(err)
	}
	_, err := c.CreateProject(ctx, in)
	if got := apiStatus(t, err); got != http.StatusConflict {
		t.Errorf("status = %d", got)
	}
}

func TestTaskTypeLifecycle(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	base, err := c.ListTaskTypes(ctx, "MOD")
	if err != nil {
		t.Fatal(err)
	}
	ty, err := c.CreateTaskType(ctx, "MOD", model.CreateTypeInput{Name: "chore"})
	if err != nil {
		t.Fatal(err)
	}
	n := "chores"
	ty, err = c.UpdateTaskType(ctx, ty.ID, model.UpdateTypeInput{Name: &n})
	if err != nil || ty.Name != n {
		t.Fatalf("update = %+v, %v", ty, err)
	}
	if err := c.DeleteTaskType(ctx, ty.ID, ""); err != nil {
		t.Fatal(err)
	}
	after, _ := c.ListTaskTypes(ctx, "MOD")
	if len(after) != len(base) {
		t.Errorf("len = %d, want %d", len(after), len(base))
	}
}

func TestStatusLifecycle(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	st, err := c.CreateStatus(ctx, "MOD", model.CreateStatusInput{Name: "review", Category: model.CategoryInProgress})
	if err != nil {
		t.Fatal(err)
	}
	n := "qa"
	st, err = c.UpdateStatus(ctx, st.ID, model.UpdateStatusInput{Name: &n})
	if err != nil || st.Name != n {
		t.Fatalf("update = %+v, %v", st, err)
	}
	if err := c.DeleteStatus(ctx, st.ID, ""); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteStatusInUseIs409(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	sts, err := c.ListStatuses(ctx, "MOD")
	if err != nil || len(sts) == 0 {
		t.Fatalf("statuses = %v, %v", sts, err)
	}
	// The default status is protected from deletion regardless of use.
	var def *model.Status
	for i := range sts {
		if sts[i].IsDefault {
			def = &sts[i]
		}
	}
	if def == nil {
		t.Fatal("no default status")
	}
	err = c.DeleteStatus(ctx, def.ID, "")
	if got := apiStatus(t, err); got != http.StatusConflict {
		t.Errorf("status = %d", got)
	}
}
