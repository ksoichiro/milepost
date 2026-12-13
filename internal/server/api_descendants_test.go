package server_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

func TestDescendantsAcrossProjects(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	mkTask(t, c, "undertaking") // MOD-1
	impl, err := c.CreateTask(ctx, "oth", model.CreateTaskInput{Title: "impl", Parent: sp("MOD-1")})
	if err != nil {
		t.Fatalf("child in another project: %v", err)
	}
	mkTask(t, c, "detail", func(in *model.CreateTaskInput) { in.Parent = sp(impl.DisplayID) }) // MOD-2
	got, err := c.Descendants(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].DisplayID != "OTH-1" || got[1].DisplayID != "MOD-2" ||
		got[1].ParentDisplayID == nil || *got[1].ParentDisplayID != "OTH-1" {
		t.Fatalf("descendants = %+v", got)
	}
	leaf, err := c.Descendants(ctx, "MOD-2")
	if err != nil || leaf == nil || len(leaf) != 0 {
		t.Fatalf("descendants of a leaf = %#v, %v, want an empty list", leaf, err)
	}
	var apiErr *client.APIError
	if _, err := c.Descendants(ctx, "MOD-99"); !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		t.Fatalf("missing task err = %v, want 404", err)
	}
}
