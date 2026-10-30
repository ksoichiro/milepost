package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

func TestRenderTaskBodyActivityOmitsValues(t *testing.T) {
	d := &model.TaskDetail{}
	d.DisplayID = "MOD-1"
	d.Activity = []model.Activity{{Actor: "owner", At: time.Date(2026, 10, 24, 11, 0, 0, 0, time.UTC), Field: "body"}}

	out := renderTask(d)
	if !strings.Contains(out, "- Activity: owner changed description, ") {
		t.Errorf("body activity line missing in:\n%s", out)
	}
	if strings.Contains(out, "(none)") {
		t.Errorf("body activity should not show values:\n%s", out)
	}
}

func TestRenderTaskPullRequests(t *testing.T) {
	d := &model.TaskDetail{}
	d.DisplayID = "MOD-1"
	d.PullRequests = []model.PullRequest{{ID: "pr-1", URL: "https://github.com/o/r/pull/33", Number: 33, Branch: "feat-x", AgentID: "agent-9"}}

	out := renderTask(d)
	for _, want := range []string{"## Pull requests", "https://github.com/o/r/pull/33", "feat-x", "agent-9"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
