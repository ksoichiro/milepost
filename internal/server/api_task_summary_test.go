package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestTaskSummaryRoundTrip(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	tk := mkTask(t, c, "First", func(in *model.CreateTaskInput) { in.Summary = sp("asked Bob about the plan") })
	if tk.Summary != "asked Bob about the plan" {
		t.Fatalf("created summary = %q", tk.Summary)
	}
	u, err := c.UpdateTask(ctx, "MOD-1", model.UpdateTaskInput{Summary: sp("decided: SQLite")})
	if err != nil || u.Summary != "decided: SQLite" {
		t.Fatalf("update = %+v, %v", u, err)
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil || d.Summary != "decided: SQLite" {
		t.Fatalf("get = %+v, %v", d, err)
	}
	if u, err = c.UpdateTask(ctx, "MOD-1", model.UpdateTaskInput{Summary: sp("")}); err != nil || u.Summary != "" {
		t.Fatalf("clear = %+v, %v", u, err)
	}
}

func TestTaskSummaryInvalidIs422(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	setupProject(t, c)
	mkTask(t, c, "First")
	for name, v := range map[string]string{"newline": "a\nb", "too long": strings.Repeat("x", 201)} {
		_, err := c.UpdateTask(context.Background(), "MOD-1", model.UpdateTaskInput{Summary: sp(v)})
		if apiStatus(t, err) != http.StatusUnprocessableEntity {
			t.Errorf("update %s: err = %v, want 422", name, err)
		}
		_, err = c.CreateTask(context.Background(), "mod", model.CreateTaskInput{Title: "x", Summary: sp(v)})
		if apiStatus(t, err) != http.StatusUnprocessableEntity {
			t.Errorf("create %s: err = %v, want 422", name, err)
		}
	}
}
