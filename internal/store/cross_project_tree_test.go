package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestParentInAnotherProject(t *testing.T) {
	t.Parallel()
	s := relSetup(t) // AAA-1, AAA-2, BBB-1
	ctx := t.Context()
	child, err := s.CreateTask(ctx, "me", "BBB", model.CreateTaskInput{Title: "impl", Parent: ptr("AAA-1")})
	if err != nil {
		t.Fatalf("create with a parent in another project: %v", err)
	}
	if child.ParentDisplayID == nil || *child.ParentDisplayID != "AAA-1" {
		t.Fatalf("parent = %v, want AAA-1", child.ParentDisplayID)
	}
	if _, err := s.UpdateTask(ctx, "me", mustDisplayID(t, "BBB-1"), model.UpdateTaskInput{Parent: ptr("AAA-2")}); err != nil {
		t.Fatalf("update with a parent in another project: %v", err)
	}
	d, err := s.GetTask(ctx, mustDisplayID(t, "AAA-1"))
	if err != nil || len(d.Children) != 1 || d.Children[0].DisplayID != child.DisplayID {
		t.Fatalf("children of AAA-1 = %+v, %v", d, err)
	}
	// A cycle is still refused when it goes through another project:
	// AAA-1 -> BBB-2 -> AAA-1.
	if _, err := s.UpdateTask(ctx, "me", mustDisplayID(t, "AAA-1"), model.UpdateTaskInput{Parent: ptr(child.DisplayID)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cycle across projects err = %v, want ErrInvalid", err)
	}
}

func TestCreateTaskRelatedToAnotherProject(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	got, err := s.CreateTask(t.Context(), "me", "AAA", model.CreateTaskInput{Title: "x", RelatedTo: []string{"BBB-1"}})
	if err != nil {
		t.Fatal(err)
	}
	rel, err := s.ListRelated(t.Context(), mustDisplayID(t, got.DisplayID))
	if err != nil || len(rel) != 1 || rel[0].DisplayID != "BBB-1" {
		t.Fatalf("related = %+v, %v", rel, err)
	}
}

func TestBlocksAcrossProjects(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	ctx := t.Context()
	a, b := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "BBB-1")
	if err := s.LinkTasks(ctx, "me", a, b, "blocks"); err != nil {
		t.Fatalf("blocks across projects: %v", err)
	}
	// The cycle check still spans projects.
	if err := s.LinkTasks(ctx, "me", b, a, "blocks"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cycle across projects err = %v, want ErrInvalid", err)
	}
}

func TestAutoStartWaitsForPrerequisiteInAnotherProject(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	mustRepoProject(t, s, "BBB")
	enableAgentAutoStart(t, s, "AAA")
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "same-project prereq", Status: ptr("Todo")}) // AAA-1
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "dependent", Status: ptr("Todo")})           // AAA-2
	mustTask(t, s, "BBB", model.CreateTaskInput{Title: "study", Status: ptr("Todo")})               // BBB-1
	ctx := t.Context()
	a1, a2, b1 := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), mustDisplayID(t, "BBB-1")
	if err := s.LinkTasks(ctx, "me", b1, a2, "blocks"); err != nil {
		t.Fatal(err)
	}
	ids := func() string {
		t.Helper()
		cands, err := s.AutoStartCandidates(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cands {
			out = append(out, c.DisplayID.String())
		}
		return fmt.Sprint(out)
	}
	if got := ids(); got != "[AAA-1]" {
		t.Fatalf("candidates = %q, want AAA-1 only", got)
	}
	// A branch of the other project's task is no base for AAA-2: it waits
	// until BBB-1 is closed.
	if _, err := s.RecordBranch(ctx, "me", b1, model.RecordBranchInput{Branch: "wb", HeadSHA: "abc1234"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "[AAA-1]" {
		t.Fatalf("candidates = %q after BBB-1 has a branch, want AAA-1 only", got)
	}
	pre, err := s.Prerequisites(ctx, a2)
	if err != nil || len(pre) != 0 {
		t.Fatalf("Prerequisites(AAA-2) = %+v, %v, want none from another project", pre, err)
	}
	// With BBB-1 closed, the same-project rules apply: one open prerequisite
	// with a tip gives a base.
	if err := s.LinkTasks(ctx, "me", a1, a2, "blocks"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(ctx, "me", b1, model.UpdateTaskInput{Status: ptr("Done")}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "[AAA-1]" {
		t.Fatalf("candidates = %q while AAA-1 has no branch, want AAA-1 only", got)
	}
	if _, err := s.RecordBranch(ctx, "me", a1, model.RecordBranchInput{Branch: "wa", HeadSHA: "def5678"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "[AAA-1 AAA-2]" {
		t.Fatalf("candidates = %q, want AAA-1 and AAA-2", got)
	}
	pre, err = s.Prerequisites(ctx, a2)
	if err != nil || len(pre) != 1 || pre[0].DisplayID != "AAA-1" {
		t.Fatalf("Prerequisites(AAA-2) = %+v, %v, want AAA-1", pre, err)
	}
}

func TestMoveTaskKeepsParentChildrenAndBlocks(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	ctx := t.Context()
	for i := 3; i <= 5; i++ {
		mustTask(t, s, "AAA", model.CreateTaskInput{Title: "x"})
	}
	// AAA-3 is a child of AAA-2, AAA-4 blocks AAA-5.
	mustUpdate(t, s, "AAA-3", model.UpdateTaskInput{Parent: ptr("AAA-2")})
	if err := s.LinkTasks(ctx, "tester", mustDisplayID(t, "AAA-4"), mustDisplayID(t, "AAA-5"), "blocks"); err != nil {
		t.Fatal(err)
	}
	child := mustMove(t, s, "AAA-3", "BBB")
	if child.Task.ParentDisplayID == nil || *child.Task.ParentDisplayID != "AAA-2" {
		t.Fatalf("moved child parent = %v, want AAA-2", child.Task.ParentDisplayID)
	}
	parent := mustMove(t, s, "AAA-2", "BBB")
	d, err := s.GetTask(ctx, mustDisplayID(t, parent.Task.DisplayID))
	if err != nil || len(d.Children) != 1 || d.Children[0].DisplayID != child.Task.DisplayID {
		t.Fatalf("children of moved parent = %+v, %v", d.Children, err)
	}
	pre := mustMove(t, s, "AAA-4", "BBB")
	rel, err := s.ListRelated(ctx, mustDisplayID(t, "AAA-5"))
	if err != nil || len(rel) != 1 || rel[0].DisplayID != pre.Task.DisplayID || rel[0].Kind != "blocked_by" {
		t.Fatalf("related of AAA-5 = %+v, %v", rel, err)
	}
}

func TestImportParentInAnotherProject(t *testing.T) {
	t.Parallel()
	src := relSetup(t)
	mustUpdate(t, src, "BBB-1", model.UpdateTaskInput{Parent: ptr("AAA-1")})
	mustUpdate(t, src, "AAA-2", model.UpdateTaskInput{Parent: ptr("BBB-1")})
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatalf("import: %v", err)
	}
	d, err := dst.GetTask(t.Context(), mustDisplayID(t, "AAA-2"))
	if err != nil || d.ParentDisplayID == nil || *d.ParentDisplayID != "BBB-1" {
		t.Fatalf("AAA-2 after import = %+v, %v", d, err)
	}
	// A parent that is in no project of the snapshot is still refused.
	bad, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range bad.Projects {
		for j := range bad.Projects[i].Tasks {
			if bad.Projects[i].Tasks[j].DisplayID == "AAA-2" {
				bad.Projects[i].Tasks[j].ParentID = ptr("nope")
			}
		}
	}
	if err := newTestStore(t).Import(t.Context(), bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown parent err = %v, want ErrInvalid", err)
	}
}

func TestDescendants(t *testing.T) {
	t.Parallel()
	s := relSetup(t) // AAA-1, AAA-2, BBB-1
	ctx := t.Context()
	// AAA-1
	// ├─ BBB-1
	// │  └─ AAA-3
	// └─ AAA-2
	mustUpdate(t, s, "BBB-1", model.UpdateTaskInput{Parent: ptr("AAA-1")})
	mustUpdate(t, s, "AAA-2", model.UpdateTaskInput{Parent: ptr("AAA-1")})
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "grandchild", Parent: ptr("BBB-1")})
	got, err := s.Descendants(ctx, mustDisplayID(t, "AAA-1"))
	if err != nil {
		t.Fatal(err)
	}
	// Depth first: a grandchild directly follows its parent. Siblings come in
	// rank order, which mixes projects, so only the shape is checked.
	var out []string
	for _, d := range got {
		out = append(out, fmt.Sprintf("%s<%s", d.DisplayID, *d.ParentDisplayID))
	}
	want1 := "[BBB-1<AAA-1 AAA-3<BBB-1 AAA-2<AAA-1]"
	want2 := "[AAA-2<AAA-1 BBB-1<AAA-1 AAA-3<BBB-1]"
	if s := fmt.Sprint(out); s != want1 && s != want2 {
		t.Fatalf("descendants = %v", out)
	}
	leaf, err := s.Descendants(ctx, mustDisplayID(t, "AAA-3"))
	if err != nil || len(leaf) != 0 {
		t.Fatalf("descendants of a leaf = %+v, %v", leaf, err)
	}
	if _, err := s.Descendants(ctx, mustDisplayID(t, "AAA-99")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task err = %v, want ErrNotFound", err)
	}
}
