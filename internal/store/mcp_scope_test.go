package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestScopedMCPTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	mustProject(t, s, "OWN")
	mustProject(t, s, "OTHER")
	first := mustTask(t, s, "OWN", model.CreateTaskInput{Title: "shared search text"})
	hidden := mustTask(t, s, "OTHER", model.CreateTaskInput{Title: "shared search text"})
	ro := s.MCPTasks([]string{first.ProjectID}, false, "mcp:client")
	rw := s.MCPTasks([]string{first.ProjectID}, true, "mcp:client")

	projects, err := ro.Projects(ctx)
	if err != nil || len(projects) != 1 || projects[0].Prefix != "OWN" {
		t.Fatalf("projects: %+v, %v", projects, err)
	}
	list, err := ro.List(ctx, "", "search text", 0, 0)
	if err != nil || len(list) != 1 || list[0].ID != first.DisplayID {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if _, err := ro.List(ctx, "OTHER", "", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope list: %v", err)
	}
	if _, err := ro.Get(ctx, hidden.DisplayID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope get: %v", err)
	}
	if _, err := ro.Create(ctx, "OWN", "blocked", "", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only create: %v", err)
	}
	if _, err := ro.Comment(ctx, first.DisplayID, "blocked"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only comment: %v", err)
	}
	if _, err := ro.Update(ctx, first.DisplayID, ptr("blocked"), nil, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only update: %v", err)
	}
	if _, err := rw.Create(ctx, "OTHER", "blocked", "", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope create: %v", err)
	}
	if _, err := rw.Comment(ctx, hidden.DisplayID, "blocked"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope comment: %v", err)
	}
	if _, err := rw.Update(ctx, hidden.DisplayID, ptr("blocked"), nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope update: %v", err)
	}
	item, err := rw.Create(ctx, "OWN", "new title", "new body", nil)
	if err != nil {
		t.Fatal(err)
	}
	item, err = rw.Update(ctx, item.ID, ptr("updated"), ptr(""), nil)
	if err != nil || item.Title != "updated" || item.Body != nil {
		t.Fatalf("update: %+v, %v", item, err)
	}
	comment, err := rw.Comment(ctx, item.ID, "verified")
	if err != nil || comment.Actor != "mcp:client" {
		t.Fatalf("comment: %+v, %v", comment, err)
	}
	detail, err := ro.Get(ctx, item.ID)
	if err != nil || detail.Task.Title != "updated" || len(detail.Comments) != 1 || detail.Comments[0].Body != "verified" {
		t.Fatalf("detail: %+v, %v", detail, err)
	}
}
