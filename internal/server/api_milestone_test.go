package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestMilestoneLifecycle(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	empty, err := c.ListMilestones(ctx, "MOD")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list = %#v, %v", empty, err)
	}
	date := "2026-12-31"
	m1, err := c.CreateMilestone(ctx, "mod", model.CreateMilestoneInput{Name: "v1", TargetDate: &date})
	if err != nil || m1.Name != "v1" {
		t.Fatalf("create = %+v, %v", m1, err)
	}
	m2, err := c.CreateMilestone(ctx, "MOD", model.CreateMilestoneInput{Name: "v2"})
	if err != nil {
		t.Fatal(err)
	}
	done := true
	up, err := c.UpdateMilestone(ctx, m1.ID, model.UpdateMilestoneInput{Completed: &done})
	if err != nil || up.CompletedAt == nil {
		t.Fatalf("update = %+v, %v", up, err)
	}
	top := "top"
	mv, err := c.MoveMilestone(ctx, m2.ID, model.MoveInput{Position: &top})
	if err != nil || mv.Rank >= m1.Rank {
		t.Fatalf("move = %+v, %v", mv, err)
	}
	list, err := c.ListMilestones(ctx, "MOD")
	if err != nil || len(list) != 2 || list[0].ID != m2.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := c.DeleteMilestone(ctx, m1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateMilestone(ctx, m1.ID, model.UpdateMilestoneInput{Completed: &done}); apiStatus(t, err) != http.StatusNotFound {
		t.Errorf("after delete: %v", err)
	}
}

func TestListMilestonesIncludesCounts(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	m, err := c.CreateMilestone(context.Background(), "MOD", model.CreateMilestoneInput{Name: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	mkTask(t, c, "open", func(in *model.CreateTaskInput) { in.Milestone = &m.Name })
	mkTask(t, c, "done", func(in *model.CreateTaskInput) { in.Milestone = &m.Name; in.Status = sp("Done") })
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/projects/MOD/milestones")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got []model.MilestoneSummary
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].OpenTaskCount != 1 || got[0].DoneTaskCount != 1 {
		t.Fatalf("milestones = %+v", got)
	}
}
