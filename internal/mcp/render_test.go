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
