package agent_test

import (
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestLocalMergeWaitsForUnmergedPrerequisite(t *testing.T) {
	e, _ := newLocalEnv(t)
	ctx := t.Context()
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "prerequisite"}); err != nil {
		t.Fatal(err)
	}
	pre := mustID(t, "MOD-2")
	if err := e.st.LinkTasks(ctx, "tester", pre, e.id, "blocks"); err != nil {
		t.Fatal(err)
	}
	// The branch does not exist in the repository, so it counts as not merged.
	if _, err := e.st.RecordBranch(ctx, "tester", pre, model.RecordBranchInput{Branch: "prereq"}); err != nil {
		t.Fatal(err)
	}

	got, err := e.m.FinishCandidates(ctx, e.id)
	if err != nil || len(got) == 0 {
		t.Fatalf("candidates = %+v, %v", got, err)
	}
	for _, c := range got {
		if c.Mergeable || c.Reason != "Merge MOD-2 first" {
			t.Errorf("candidate %s = %+v, want blocked by MOD-2", c.URL, c)
		}
	}

	// A finished prerequisite no longer holds the merge back.
	if _, err := e.st.UpdateTask(ctx, "tester", pre, model.UpdateTaskInput{Status: ptrTo("Done")}); err != nil {
		t.Fatal(err)
	}
	got, err = e.m.FinishCandidates(ctx, e.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if !c.Mergeable {
			t.Errorf("candidate %s = %+v, want mergeable", c.URL, c)
		}
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestLocalMergeIgnoresPrerequisiteInAnotherProject(t *testing.T) {
	e, _ := newLocalEnv(t)
	ctx := t.Context()
	if _, err := e.st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "OTH", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTask(ctx, "tester", "OTH", model.CreateTaskInput{Title: "study"}); err != nil {
		t.Fatal(err)
	}
	pre := mustID(t, "OTH-1")
	if err := e.st.LinkTasks(ctx, "tester", pre, e.id, "blocks"); err != nil {
		t.Fatal(err)
	}
	// Its branch is in another repository, so it does not hold the merge back.
	if _, err := e.st.RecordBranch(ctx, "tester", pre, model.RecordBranchInput{Branch: "prereq"}); err != nil {
		t.Fatal(err)
	}
	got, err := e.m.FinishCandidates(ctx, e.id)
	if err != nil || len(got) == 0 {
		t.Fatalf("candidates = %+v, %v", got, err)
	}
	for _, c := range got {
		if !c.Mergeable {
			t.Errorf("candidate %s = %+v, want mergeable", c.URL, c)
		}
	}
}
