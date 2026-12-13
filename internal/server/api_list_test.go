package server_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

func TestListTasksQueryAndPaging(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	for i := 1; i <= 5; i++ {
		i := i
		mkTask(t, c, fmt.Sprintf("task %d", i), func(in *model.CreateTaskInput) {
			if i%2 == 0 {
				in.Priority = sp("P0")
			}
		})
	}

	p1, err := c.ListTasks(ctx, model.ListOptions{Limit: 2})
	if err != nil || len(p1.Items) != 2 || p1.NextCursor == "" {
		t.Fatalf("page 1 = %+v, %v", p1, err)
	}
	p2, err := c.ListTasks(ctx, model.ListOptions{Limit: 2, Cursor: p1.NextCursor})
	if err != nil || len(p2.Items) != 2 || p2.Items[0].ID == p1.Items[0].ID {
		t.Fatalf("page 2 = %+v, %v", p2, err)
	}
	p3, err := c.ListTasks(ctx, model.ListOptions{Limit: 2, Cursor: p2.NextCursor})
	if err != nil || len(p3.Items) != 1 || p3.NextCursor != "" {
		t.Fatalf("page 3 = %+v, %v", p3, err)
	}

	f, err := c.ListTasks(ctx, model.ListOptions{Query: "priority:P0"})
	if err != nil || len(f.Items) != 2 {
		t.Fatalf("filtered = %+v, %v", f, err)
	}
	if _, err := c.ListTasks(ctx, model.ListOptions{Sort: "bogus"}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("bad sort: %v", err)
	}
	if _, err := c.ListTasks(ctx, model.ListOptions{Limit: -1}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("negative limit: %v", err)
	}
}

func TestListBadQueryIs400(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	setupProject(t, c)
	_, err := c.ListTasks(context.Background(), model.ListOptions{Query: "bogus:x"})
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(ae.Detail, "bogus:x") {
		t.Errorf("detail %q should contain the bad token", ae.Detail)
	}
}

func TestSearchHitsIncludeSnippet(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	mkTask(t, c, "Fix the zebra crossing")
	mkTask(t, c, "Unrelated")
	hits, err := c.Search(ctx, "zebra", 0)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, %v", hits, err)
	}
	if hits[0].Task.Title != "Fix the zebra crossing" || !strings.Contains(hits[0].Snippet, "zebra") {
		t.Errorf("hit = %+v", hits[0])
	}
	if _, err := c.Search(ctx, "zebra", -1); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("negative limit: %v", err)
	}
}
