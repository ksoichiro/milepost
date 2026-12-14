package store

import (
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func mustWorkKind(t *testing.T, s *Store, in model.CreateWorkKindInput) *model.WorkKind {
	t.Helper()
	k, err := s.CreateWorkKind(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func useWorkKinds(t *testing.T, s *Store, prefix string, names ...string) *model.Project {
	t.Helper()
	p, err := s.UpdateProject(t.Context(), "owner", prefix, model.UpdateProjectInput{WorkKinds: &names})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWorkKindValidation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: " review ", Color: "#bc4c00"})
	for _, in := range []model.CreateWorkKindInput{
		{Name: ""},
		{Name: "Bug"}, // a fixed refine label
		{Name: "a,b"},
		{Name: "x", Color: "red"},
		{Name: "x", AgentInstructions: string(make([]byte, model.MaxRefineInstructions+1))},
	} {
		if _, err := s.CreateWorkKind(t.Context(), in); !errors.Is(err, ErrInvalid) {
			t.Errorf("create %+v err = %v, want ErrInvalid", in.Name, err)
		}
	}
	if _, err := s.CreateWorkKind(t.Context(), model.CreateWorkKindInput{Name: "REVIEW"}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate name err = %v, want ErrConflict", err)
	}
	ks, err := s.ListWorkKinds(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ks) != 1 || ks[0].Name != "review" {
		t.Errorf("kinds = %+v, want one trimmed review", ks)
	}
}

func TestProjectWorkKindsFollowRenameAndDelete(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	review := mustWorkKind(t, s, model.CreateWorkKindInput{Name: "review"})
	spike := mustWorkKind(t, s, model.CreateWorkKindInput{Name: "spike"})

	if _, err := s.UpdateProject(t.Context(), "owner", "MOD", model.UpdateProjectInput{WorkKinds: &[]string{"nope"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown kind err = %v, want ErrInvalid", err)
	}
	p := useWorkKinds(t, s, "MOD", "SPIKE", "review", "spike")
	if fmt.Sprint(p.WorkKinds) != "[spike review]" {
		t.Fatalf("work kinds = %v, want [spike review] (canonical, deduplicated, in order)", p.WorkKinds)
	}

	if _, err := s.UpdateWorkKind(t.Context(), review.ID, model.UpdateWorkKindInput{Name: ptr("pr-review")}); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetProject(t.Context(), "MOD")
	if fmt.Sprint(p.WorkKinds) != "[spike pr-review]" {
		t.Errorf("after rename = %v, want [spike pr-review]", p.WorkKinds)
	}
	if err := s.DeleteWorkKind(t.Context(), spike.ID); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetProject(t.Context(), "MOD")
	if fmt.Sprint(p.WorkKinds) != "[pr-review]" {
		t.Errorf("after delete = %v, want [pr-review]", p.WorkKinds)
	}
	if err := s.DeleteWorkKind(t.Context(), spike.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestRefineWorkKinds(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "review", Color: "#bc4c00", Description: "Answers review comments", RefineInstructions: "List the comments."})
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "unused", RefineInstructions: "Never shown."})

	// Not used by the project: refine neither sees it nor keeps its label.
	r, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(rc.WorkKinds) != 0 {
		t.Errorf("work kinds before opting in = %+v", rc.WorkKinds)
	}
	if err := s.SucceedRefinementLabeled(t.Context(), r.ID, "t", "b", "review", nil, "c"); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetTask(t.Context(), id)
	if d.Refinements[0].ProposedLabel != nil {
		t.Errorf("proposed label = %v, want none for a kind the project does not use", *d.Refinements[0].ProposedLabel)
	}

	useWorkKinds(t, s, "MOD", "review")
	r, rc, err = s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.RefineWorkKind{{Name: "review", Description: "Answers review comments", Instructions: "List the comments."}}
	if fmt.Sprint(rc.WorkKinds) != fmt.Sprint(want) {
		t.Errorf("work kinds = %+v, want %+v", rc.WorkKinds, want)
	}
	if err := s.SucceedRefinementLabeled(t.Context(), r.ID, "t", "b", "Review", nil, "c"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.GetTask(t.Context(), id)
	if got := strVal(d.Refinements[0].ProposedLabel); got != "review" {
		t.Fatalf("proposed label = %q, want review", got)
	}
	out, err := s.ApplyRefinement(t.Context(), "owner", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := labelNamesOf(out); fmt.Sprint(got) != "[review]" {
		t.Errorf("labels = %v, want [review]", got)
	}
	labels, _ := s.ListLabelSummaries(t.Context(), "MOD")
	if len(labels) != 1 || labels[0].Color != "#bc4c00" || labels[0].Description != "Answers review comments" {
		t.Errorf("project labels = %+v, want the kind's color and description", labels)
	}

	// The label is on the task now, so the next run must follow the kind.
	_, rc, err = s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(rc.WorkKinds) != 1 || !rc.WorkKinds[0].OnTask {
		t.Errorf("work kinds on a labeled task = %+v, want OnTask", rc.WorkKinds)
	}
}

func TestAutoStartCandidateWorkKindInstructions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	enableAgentAutoStart(t, s, "AAA")
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "review", AgentInstructions: "Answer the review."})
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "spike", AgentInstructions: "Do not commit."})
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "quiet"})
	useWorkKinds(t, s, "AAA", "spike", "review", "quiet")
	for _, n := range []string{"review", "spike", "quiet"} {
		if _, err := s.CreateLabel(t.Context(), "owner", "AAA", model.CreateLabelInput{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "both", Status: ptr("Todo")})
	if _, err := s.UpdateTask(t.Context(), "owner", mustDisplayID(t, "AAA-1"), model.UpdateTaskInput{Labels: &[]string{"review", "spike", "quiet"}}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "none", Status: ptr("Todo")})

	cs, err := s.AutoStartCandidates(t.Context(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range cs {
		got[c.Title] = c.WorkKindInstructions
	}
	// In the project's order, empty instructions skipped.
	if got["both"] != "Do not commit.\n\nAnswer the review." {
		t.Errorf("both = %q", got["both"])
	}
	if got["none"] != "" {
		t.Errorf("none = %q, want empty", got["none"])
	}
}

func TestWorkKindsExportImport(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "review", RefineInstructions: "r", AgentInstructions: "a"})
	useWorkKinds(t, s, "MOD", "review")
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	ks, _ := dst.ListWorkKinds(t.Context())
	if len(ks) != 1 || ks[0].Name != "review" || ks[0].RefineInstructions != "r" || ks[0].AgentInstructions != "a" {
		t.Errorf("imported kinds = %+v", ks)
	}
	p, _ := dst.GetProject(t.Context(), "MOD")
	if fmt.Sprint(p.WorkKinds) != "[review]" {
		t.Errorf("imported project kinds = %v", p.WorkKinds)
	}

	snap.WorkKinds = nil
	if err := newTestStore(t).Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
		t.Errorf("import of a project naming a missing kind err = %v, want ErrInvalid", err)
	}
}

func TestAutoStartCandidatesSkipWorkKind(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	mustRepoProject(t, s, "BBB")
	enableAgentAutoStart(t, s, "AAA", "BBB")
	k := mustWorkKind(t, s, model.CreateWorkKindInput{Name: "decision", SkipAutoStart: true})
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "review"})
	// BBB defines the label but does not list the kind, so the label means nothing there.
	useWorkKinds(t, s, "AAA", "decision", "review")
	for _, p := range []string{"AAA", "BBB"} {
		for _, n := range []string{"decision", "review"} {
			if _, err := s.CreateLabel(t.Context(), "owner", p, model.CreateLabelInput{Name: n}); err != nil {
				t.Fatal(err)
			}
		}
	}
	add := func(prefix, title string, labels ...string) {
		t.Helper()
		mustTask(t, s, prefix, model.CreateTaskInput{Title: title, Status: ptr("Todo"), Labels: labels})
	}
	add("AAA", "decide")                      // AAA-1, no label
	add("AAA", "decide it", "decision")       // AAA-2
	add("AAA", "review it", "review")         // AAA-3
	add("BBB", "not a kind here", "decision") // BBB-1

	since := time.Now().Add(-time.Hour)
	sorted := func() string {
		got := candidateIDs(t, s, since)
		sort.Strings(got)
		return fmt.Sprint(got)
	}
	if got, want := sorted(), "[AAA-1 AAA-3 BBB-1]"; got != want {
		t.Errorf("candidates = %v, want %s", got, want)
	}
	// Clearing the flag brings the task back.
	if _, err := s.UpdateWorkKind(t.Context(), k.ID, model.UpdateWorkKindInput{SkipAutoStart: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if got, want := sorted(), "[AAA-1 AAA-2 AAA-3 BBB-1]"; got != want {
		t.Errorf("candidates after clearing the flag = %v, want %s", got, want)
	}
}

func TestWorkKindSkipAutoStartRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustWorkKind(t, s, model.CreateWorkKindInput{Name: "decision", SkipAutoStart: true})
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	ks, _ := dst.ListWorkKinds(t.Context())
	if len(ks) != 1 || !ks[0].SkipAutoStart {
		t.Errorf("imported kinds = %+v, want skip_auto_start set", ks)
	}
}
