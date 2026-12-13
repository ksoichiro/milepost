package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func mustLabel(t *testing.T, s *Store, prefix, name string) *model.Label {
	t.Helper()
	l, err := s.CreateLabel(t.Context(), "tester", prefix, model.CreateLabelInput{Name: name})
	if err != nil {
		t.Fatalf("CreateLabel(%q): %v", name, err)
	}
	return l
}

func setLabels(t *testing.T, s *Store, id string, names ...string) *model.Task {
	t.Helper()
	did, _ := model.ParseDisplayID(id)
	got, err := s.UpdateTask(t.Context(), "tester", did, model.UpdateTaskInput{Labels: &names})
	if err != nil {
		t.Fatalf("UpdateTask labels %v: %v", names, err)
	}
	return got
}

func labelNamesOf(tk *model.Task) []string {
	out := []string{}
	for _, l := range tk.Labels {
		out = append(out, l.Name)
	}
	return out
}

func TestLabelCreateValidatesAndRejectsDuplicates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 0)
	l, err := s.CreateLabel(t.Context(), "tester", "LB", model.CreateLabelInput{Name: " bug ", Color: "#ff0000", Description: "broken"})
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "bug" || l.Color != "#ff0000" || l.Description != "broken" {
		t.Fatalf("label = %+v", l)
	}
	if _, err := s.CreateLabel(t.Context(), "tester", "LB", model.CreateLabelInput{Name: "BUG"}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate err = %v, want ErrConflict", err)
	}
	if _, err := s.CreateLabel(t.Context(), "tester", "LB", model.CreateLabelInput{Name: " "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty name err = %v, want ErrInvalid", err)
	}
	if _, err := s.CreateLabel(t.Context(), "tester", "LB", model.CreateLabelInput{Name: "x", Color: "red"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad color err = %v, want ErrInvalid", err)
	}
	// The same name may exist in another project.
	seedTasks(t, s, "LC", 0)
	mustLabel(t, s, "LC", "bug")
}

func TestLabelUpdate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 0)
	a := mustLabel(t, s, "LB", "a")
	mustLabel(t, s, "LB", "b")
	got, err := s.UpdateLabel(t.Context(), "tester", a.ID, model.UpdateLabelInput{Name: ptr("renamed"), Color: ptr("#00ff00"), Description: ptr("d")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "renamed" || got.Color != "#00ff00" || got.Description != "d" {
		t.Fatalf("label = %+v", got)
	}
	if _, err := s.UpdateLabel(t.Context(), "tester", a.ID, model.UpdateLabelInput{Name: ptr("B")}); !errors.Is(err, ErrConflict) {
		t.Errorf("rename to existing err = %v, want ErrConflict", err)
	}
	got, err = s.UpdateLabel(t.Context(), "tester", a.ID, model.UpdateLabelInput{Color: ptr("")})
	if err != nil || got.Color != "" {
		t.Errorf("clear color = %+v, %v", got, err)
	}
	if _, err := s.UpdateLabel(t.Context(), "tester", "nope", model.UpdateLabelInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id err = %v, want ErrNotFound", err)
	}
}

func TestTaskLabelsSetListAndActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 2)
	mustLabel(t, s, "LB", "bug")
	mustLabel(t, s, "LB", "ui")

	got := setLabels(t, s, "LB-1", "ui", "BUG", "ui")
	if want := []string{"bug", "ui"}; !slices.Equal(labelNamesOf(got), want) {
		t.Fatalf("labels = %v, want %v", labelNamesOf(got), want)
	}
	setLabels(t, s, "LB-2", "ui")

	did, _ := model.ParseDisplayID("LB-1")
	d, err := s.GetTask(t.Context(), did)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Labels) != 2 {
		t.Fatalf("detail labels = %+v", d.Labels)
	}
	var change *model.Activity
	for i := range d.Activity {
		if d.Activity[i].Field == "labels" {
			change = &d.Activity[i]
		}
	}
	if change == nil || change.OldValue != nil || change.NewValue == nil || *change.NewValue != "bug, ui" {
		t.Fatalf("labels activity = %+v", change)
	}

	page, err := s.ListTasks(t.Context(), model.ListOptions{Query: "project:LB label:bug"})
	if err != nil || len(page.Items) != 1 || page.Items[0].DisplayID != "LB-1" || len(page.Items[0].Labels) != 2 {
		t.Fatalf("label:bug = %+v, %v", page, err)
	}
	page, _ = s.ListTasks(t.Context(), model.ListOptions{Query: "project:LB label:bug label:UI"})
	if len(page.Items) != 2 {
		t.Errorf("label:bug label:UI = %d tasks, want 2 (OR)", len(page.Items))
	}
	page, _ = s.ListTasks(t.Context(), model.ListOptions{Query: "project:LB -label:bug"})
	if len(page.Items) != 1 || page.Items[0].DisplayID != "LB-2" {
		t.Errorf("-label:bug = %+v", page.Items)
	}

	// Setting the same set again is not a change.
	before := len(d.Activity)
	setLabels(t, s, "LB-1", "ui", "bug")
	d, _ = s.GetTask(t.Context(), did)
	if len(d.Activity) != before {
		t.Errorf("activity grew from %d to %d on a no-op", before, len(d.Activity))
	}
	if got := setLabels(t, s, "LB-1"); len(got.Labels) != 0 || got.Labels == nil {
		t.Errorf("cleared labels = %#v, want empty non-nil", got.Labels)
	}
}

func TestTaskLabelsRejectUnknownAndOtherProject(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 1)
	seedTasks(t, s, "LC", 0)
	mustLabel(t, s, "LC", "other")
	did, _ := model.ParseDisplayID("LB-1")
	for _, name := range []string{"missing", "other"} {
		if _, err := s.UpdateTask(t.Context(), "tester", did, model.UpdateTaskInput{Labels: &[]string{name}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("label %q err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestDeleteLabelDetachesTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 1)
	bug := mustLabel(t, s, "LB", "bug")
	mustLabel(t, s, "LB", "ui")
	setLabels(t, s, "LB-1", "bug", "ui")

	sums, err := s.ListLabelSummaries(t.Context(), "LB")
	if err != nil || len(sums) != 2 || sums[0].Name != "bug" || sums[0].OpenTaskCount != 1 {
		t.Fatalf("summaries = %+v, %v", sums, err)
	}
	if err := s.DeleteLabel(t.Context(), "tester", bug.ID); err != nil {
		t.Fatal(err)
	}
	did, _ := model.ParseDisplayID("LB-1")
	d, err := s.GetTask(t.Context(), did)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(labelNamesOf(&d.Task), []string{"ui"}) {
		t.Errorf("labels after delete = %v", labelNamesOf(&d.Task))
	}
	last := d.Activity[len(d.Activity)-1]
	if last.Field != "labels" || last.OldValue == nil || *last.OldValue != "bug, ui" || last.NewValue == nil || *last.NewValue != "ui" {
		t.Errorf("last activity = %+v", last)
	}
	if err := s.DeleteLabel(t.Context(), "tester", bug.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestUpdateTaskAddAndRemoveLabels(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 1)
	mustLabel(t, s, "LB", "a")
	mustLabel(t, s, "LB", "b")
	mustLabel(t, s, "LB", "c")
	setLabels(t, s, "LB-1", "a")
	did, _ := model.ParseDisplayID("LB-1")

	got, err := s.UpdateTask(t.Context(), "tester", did, model.UpdateTaskInput{AddLabels: []string{"C", "b", "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if names := labelNamesOf(got); !slices.Equal(names, []string{"a", "b", "c"}) {
		t.Fatalf("after add = %v", names)
	}
	// Removing a label the task does not carry is not an error.
	got, err = s.UpdateTask(t.Context(), "tester", did, model.UpdateTaskInput{RemoveLabels: []string{"A"}, AddLabels: []string{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	if names := labelNamesOf(got); !slices.Equal(names, []string{"b", "c"}) {
		t.Fatalf("after remove = %v", names)
	}
	got, err = s.UpdateTask(t.Context(), "tester", did, model.UpdateTaskInput{RemoveLabels: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if names := labelNamesOf(got); !slices.Equal(names, []string{"b", "c"}) {
		t.Fatalf("after no-op remove = %v", names)
	}
	d, err := s.GetTask(t.Context(), did)
	if err != nil {
		t.Fatal(err)
	}
	var vals []string
	for _, a := range d.Activity {
		if a.Field == "labels" {
			vals = append(vals, derefStr(a.NewValue))
		}
	}
	if want := []string{"a", "a, b, c", "b, c"}; !slices.Equal(vals, want) {
		t.Errorf("labels activity = %v, want %v", vals, want)
	}
}

func TestUpdateTaskLabelEditErrors(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 1)
	mustLabel(t, s, "LB", "a")
	did, _ := model.ParseDisplayID("LB-1")
	all := []string{"a"}
	for name, in := range map[string]model.UpdateTaskInput{
		"unknown add":      {AddLabels: []string{"nope"}},
		"unknown remove":   {RemoveLabels: []string{"nope"}},
		"replace with add": {Labels: &all, AddLabels: []string{"a"}},
		"add and remove":   {AddLabels: []string{"a"}, RemoveLabels: []string{"A"}},
	} {
		if _, err := s.UpdateTask(t.Context(), "tester", did, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	d, err := s.GetTask(t.Context(), did)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Labels) != 0 {
		t.Errorf("labels = %v, want none after refused edits", d.Labels)
	}
}

func TestCreateTaskWithLabels(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "LB", 0)
	mustLabel(t, s, "LB", "a")
	mustLabel(t, s, "LB", "b")
	got, err := s.CreateTask(t.Context(), "tester", "LB", model.CreateTaskInput{Title: "x", Labels: []string{"B", "a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if names := labelNamesOf(got); !slices.Equal(names, []string{"a", "b"}) {
		t.Fatalf("labels = %v", names)
	}
	if _, err := s.CreateTask(t.Context(), "tester", "LB", model.CreateTaskInput{Title: "y", Labels: []string{"nope"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown label err = %v, want ErrInvalid", err)
	}
	// The refused create did not use up a number.
	next, err := s.CreateTask(t.Context(), "tester", "LB", model.CreateTaskInput{Title: "z"})
	if err != nil {
		t.Fatal(err)
	}
	if next.DisplayID != "LB-2" {
		t.Errorf("next = %s, want LB-2", next.DisplayID)
	}
}
