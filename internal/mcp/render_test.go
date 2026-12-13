package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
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

func TestRenderTaskPullRequestStatus(t *testing.T) {
	at := time.Date(2026, 10, 31, 21, 40, 0, 0, time.UTC)
	st, ck, mg := "OPEN", "failing", "MERGEABLE"
	d := &model.TaskDetail{}
	d.DisplayID = "MOD-1"
	d.PullRequests = []model.PullRequest{
		{ID: "pr-1", URL: "https://github.com/o/r/pull/1", Number: 1, State: &st, Checks: &ck, Mergeable: &mg, CheckedAt: &at},
		{ID: "pr-2", URL: "https://github.com/o/r/pull/2", Number: 2},
	}
	out := renderTask(d)
	if !strings.Contains(out, "(id pr-1): open, checks failing, mergeable (checked ") {
		t.Errorf("checked line lacks status:\n%s", out)
	}
	if !strings.Contains(out, "- https://github.com/o/r/pull/2 (id pr-2)\n") {
		t.Errorf("unchecked line changed:\n%s", out)
	}
}

func TestRenderTaskBranches(t *testing.T) {
	d := &model.TaskDetail{}
	d.DisplayID = "MOD-1"
	d.Branches = []model.TaskBranch{
		{ID: "br-1", Branch: "feat-x", AgentID: "agent-9", Merge: model.BranchMerge{Stage: model.BranchStageMerged, MergeCommit: "0123456789", Known: true}},
		{ID: "br-2", Branch: "feat-y", Merge: model.BranchMerge{Stage: model.BranchStageBranch, Known: true}},
	}
	out := renderTask(d)
	for _, want := range []string{"## Branches", "- feat-x (id br-1), agent agent-9: merged (0123456)", "- feat-y (id br-2): not merged"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
