package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestAgentJobCreateComplete(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "AJ", 1)
	id := mustDisplayID(t, "AJ-1")
	urls := []string{"https://github.com/o/r/pull/1"}
	j, err := s.CreateAgentJob(t.Context(), "owner", id, "finish", urls, "Done")
	if err != nil {
		t.Fatal(err)
	}
	if j.ID == "" || j.TaskID == "" || j.DisplayID != "AJ-1" || j.Kind != "finish" || j.State != "running" ||
		j.Actor != "owner" || j.Status != "Done" || !slices.Equal(j.Merge, urls) || j.FinishedAt != nil {
		t.Fatalf("created = %+v", j)
	}
	if j.Merged == nil || j.KeptWorktrees == nil || len(j.Merged) != 0 || len(j.KeptWorktrees) != 0 {
		t.Fatalf("result slices must be empty, not nil: %+v", j)
	}

	done, err := s.CompleteAgentJob(t.Context(), j.ID, urls, []string{"/wt"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if done.State != "succeeded" || done.FinishedAt == nil || done.Error != "" ||
		!slices.Equal(done.Merged, urls) || !slices.Equal(done.KeptWorktrees, []string{"/wt"}) ||
		!slices.Equal(done.Merge, urls) || done.Status != "Done" {
		t.Fatalf("completed = %+v", done)
	}
	if _, err := s.CompleteAgentJob(t.Context(), j.ID, nil, nil, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("second complete err = %v, want ErrConflict", err)
	}

	j2, err := s.CreateAgentJob(t.Context(), "owner", id, "finish", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if j2.Merge == nil || len(j2.Merge) != 0 {
		t.Fatalf("Merge = %#v, want empty non-nil", j2.Merge)
	}
	failed, err := s.CompleteAgentJob(t.Context(), j2.ID, nil, nil, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != "failed" || failed.Error != "boom" || failed.FinishedAt == nil {
		t.Fatalf("failed = %+v", failed)
	}
	got, err := s.GetAgentJob(t.Context(), j2.ID)
	if err != nil || got.State != "failed" || got.Error != "boom" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := s.GetAgentJob(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get unknown err = %v", err)
	}
	if _, err := s.CompleteAgentJob(t.Context(), "nope", nil, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("complete unknown err = %v", err)
	}
}

func TestAgentJobList(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "AL", 2)
	a, b := mustDisplayID(t, "AL-1"), mustDisplayID(t, "AL-2")
	var ids []string
	for i := range 55 {
		id := a
		if i%2 == 1 {
			id = b
		}
		j, err := s.CreateAgentJob(t.Context(), "owner", id, "finish", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
		time.Sleep(time.Millisecond)
	}
	all, err := s.ListAgentJobs(t.Context(), model.AgentJobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 50 || all[0].ID != ids[54] || all[1].ID != ids[53] {
		t.Fatalf("default list: len %d, first %s", len(all), all[0].ID)
	}
	forB, err := s.ListAgentJobs(t.Context(), model.AgentJobFilter{Task: &b, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(forB) != 27 || forB[0].ID != ids[53] {
		t.Fatalf("task filter: len %d", len(forB))
	}
	if _, err := s.CompleteAgentJob(t.Context(), ids[0], nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	ok, err := s.ListAgentJobs(t.Context(), model.AgentJobFilter{State: "succeeded"})
	if err != nil || len(ok) != 1 || ok[0].ID != ids[0] {
		t.Fatalf("state filter: %+v, %v", ok, err)
	}
	two, err := s.ListAgentJobs(t.Context(), model.AgentJobFilter{Limit: 2})
	if err != nil || len(two) != 2 {
		t.Fatalf("limit: %d, %v", len(two), err)
	}
}

func TestFailRunningAgentJobs(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "AF", 1)
	id := mustDisplayID(t, "AF-1")
	run1, _ := s.CreateAgentJob(t.Context(), "owner", id, "finish", nil, "")
	run2, _ := s.CreateAgentJob(t.Context(), "owner", id, "finish", nil, "")
	ok, _ := s.CreateAgentJob(t.Context(), "owner", id, "finish", nil, "")
	if _, err := s.CompleteAgentJob(t.Context(), ok.ID, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	n, err := s.FailRunningAgentJobs(t.Context(), "server restarted")
	if err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	for _, r := range []*model.AgentJob{run1, run2} {
		got, err := s.GetAgentJob(t.Context(), r.ID)
		if err != nil || got.State != "failed" || got.Error != "server restarted" || got.FinishedAt == nil {
			t.Fatalf("got = %+v, %v", got, err)
		}
	}
	got, _ := s.GetAgentJob(t.Context(), ok.ID)
	if got.State != "succeeded" || got.Error != "" {
		t.Fatalf("succeeded job changed: %+v", got)
	}
	if n, err := s.FailRunningAgentJobs(t.Context(), "x"); err != nil || n != 0 {
		t.Fatalf("second n = %d, err = %v", n, err)
	}
}

func TestAgentJobUnknownTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "AU", 1)
	if _, err := s.CreateAgentJob(t.Context(), "owner", mustDisplayID(t, "AU-9"), "finish", nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	missing := mustDisplayID(t, "ZZ-1")
	if _, err := s.ListAgentJobs(t.Context(), model.AgentJobFilter{Task: &missing}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list err = %v, want ErrNotFound", err)
	}
}

func TestCreateStartJob(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "SJ", 1)
	id := mustDisplayID(t, "SJ-1")
	j, err := s.CreateStartJob(t.Context(), "owner", id, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if j.Kind != model.AgentJobStart || j.State != model.AgentJobRunning || j.SessionID != "sess-1" ||
		j.Merge == nil || len(j.Merge) != 0 || j.Status != "" {
		t.Fatalf("created = %+v", j)
	}
	got, err := s.GetAgentJob(t.Context(), j.ID)
	if err != nil || got.SessionID != "sess-1" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	list, err := s.ListAgentJobs(t.Context(), model.AgentJobFilter{Task: &id})
	if err != nil || len(list) != 1 || list[0].SessionID != "sess-1" {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestCompleteStartJobFailed(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "SK", 1)
	j, err := s.CreateStartJob(t.Context(), "owner", mustDisplayID(t, "SK-1"), "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.CompleteAgentJob(t.Context(), j.ID, nil, nil, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if done.State != model.AgentJobFailed || done.Error != "boom" || done.SessionID != "sess-1" ||
		done.Merged == nil || len(done.Merged) != 0 {
		t.Fatalf("done = %+v", done)
	}
}
