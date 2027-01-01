package markdown

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/snapshot"
)

func sp(s string) *string { return &s }

func fixture() *model.Snapshot {
	t0 := time.Date(2026, 10, 24, 9, 0, 0, 0, time.UTC)
	jst := time.FixedZone("JST", 9*3600)
	p1 := model.P1
	mod := model.ProjectSnapshot{
		Project: model.Project{ID: "p-mod", Prefix: "MOD", Name: "Modules", Description: "Module work."},
		Statuses: []model.Status{
			{Name: "Backlog", Category: model.CategoryBacklog},
			{Name: "Todo", Category: model.CategoryTodo},
		},
		TaskTypes: []model.TaskType{{Name: "task"}, {Name: "bug"}},
		Milestones: []model.Milestone{
			{Name: "v0.3", TargetDate: sp("2026-11-01")},
			{Name: "later"},
		},
		Tasks: []model.TaskSnapshot{
			{Task: model.Task{
				ID: "t-mod-2", Prefix: "MOD", Number: 2, DisplayID: "MOD-2", Title: "Child | pipe",
				Body: sp("Child body"), TypeName: "task", StatusName: "Todo", StatusCategory: model.CategoryTodo,
				Priority: &p1, Rank: "a0", ParentID: sp("t-mod-1"), ParentDisplayID: sp("MOD-1"),
				CreatedAt: t0, UpdatedAt: t0.In(jst),
			}, Comments: []model.Comment{{Actor: "claude-code", Body: "done it", CreatedAt: time.Date(2026, 10, 24, 18, 12, 33, 0, jst)}}},
			{Task: model.Task{
				ID: "t-mod-1", Prefix: "MOD", Number: 1, DisplayID: "MOD-1", Title: "Parent",
				TypeName: "task", StatusName: "Backlog", StatusCategory: model.CategoryBacklog,
				Rank: "b0", CreatedAt: t0, UpdatedAt: t0,
			}},
		},
	}
	web := model.ProjectSnapshot{
		Project: model.Project{ID: "p-web", Prefix: "WEB", Name: "Web"},
		Tasks: []model.TaskSnapshot{{Task: model.Task{
			ID: "t-web-1", Prefix: "WEB", Number: 1, DisplayID: "WEB-1", Title: "Web task",
			TypeName: "task", StatusName: "Todo", StatusCategory: model.CategoryTodo, Rank: "a0",
			CreatedAt: t0, UpdatedAt: t0,
		}}},
	}
	return &model.Snapshot{
		Version:   1,
		Projects:  []model.ProjectSnapshot{web, mod},
		Relations: []model.Relation{{TaskAID: "t-web-1", TaskBID: "t-mod-2", Kind: "related"}},
	}
}

func render(t *testing.T, snap *model.Snapshot, prefixes []string) map[string]string {
	t.Helper()
	files, err := Render(snap, prefixes)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, f := range files {
		m[f.Path] = string(f.Content)
	}
	return m
}

func paths(files []File) []string {
	var p []string
	for _, f := range files {
		p = append(p, f.Path)
	}
	return p
}

func TestRenderLayout(t *testing.T) {
	files, err := Render(fixture(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(paths(files), ",")
	want := "MOD/README.md,MOD/MOD-1.md,MOD/MOD-2.md,WEB/README.md,WEB/WEB-1.md"
	if got != want {
		t.Errorf("paths = %s, want %s", got, want)
	}
}

func TestTaskFileFrontMatterAndBody(t *testing.T) {
	got := render(t, fixture(), nil)["MOD/MOD-2.md"]
	want := `---
id: "MOD-2"
project: "MOD"
title: "Child | pipe"
type: "task"
status: "Todo"
status_category: "todo"
priority: "P1"
milestone: null
parent: "MOD-1"
children: []
related: ["WEB-1"]
created_at: "2026-10-24T09:00:00Z"
updated_at: "2026-10-24T09:00:00Z"
completed_at: null
---

# Child | pipe

Child body

## Comments

### claude-code, 2026-10-24T09:12:33Z

done it
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestNilBodyAndNoComments(t *testing.T) {
	got := render(t, fixture(), nil)["MOD/MOD-1.md"]
	if !strings.HasSuffix(got, "---\n\n# Parent\n") {
		t.Errorf("unexpected tail:\n%s", got)
	}
	for _, s := range []string{"## Comments", "priority: null", `children: ["MOD-2"]`, "parent: null"} {
		wantIn := s != "## Comments"
		if strings.Contains(got, s) != wantIn {
			t.Errorf("contains(%q) = %v, want %v", s, !wantIn, wantIn)
		}
	}
}

func TestFrontMatterQuotesEveryString(t *testing.T) {
	snap := fixture()
	snap.Projects[1].Tasks[0].Title = `He said "hi": \ ok`
	snap.Projects[1].Tasks[1].Title = "two\nlines"
	got := render(t, snap, nil)
	if !strings.Contains(got["MOD/MOD-2.md"], `title: "He said \"hi\": \\ ok"`) {
		t.Errorf("quote escaping missing:\n%s", got["MOD/MOD-2.md"])
	}
	if !strings.Contains(got["MOD/MOD-1.md"], `title: "two\nlines"`) {
		t.Errorf("newline escaping missing:\n%s", got["MOD/MOD-1.md"])
	}
}

func TestBodyStartingWithFrontMatterDelimiter(t *testing.T) {
	snap := fixture()
	snap.Projects[1].Tasks[0].Body = sp("---\nnot front matter")
	got := render(t, snap, nil)["MOD/MOD-2.md"]
	if !strings.Contains(got, "# Child | pipe\n\n---\nnot front matter\n") {
		t.Errorf("body not verbatim:\n%s", got)
	}
	if !strings.HasPrefix(got, "---\n") || strings.Index(got, "\n---\n") > strings.Index(got, "# ") {
		t.Errorf("front matter block malformed:\n%s", got)
	}
}

func TestReadmeListsTasksInRankOrder(t *testing.T) {
	got := render(t, fixture(), nil)["MOD/README.md"]
	want := `# Modules

Module work.

## Statuses

- Backlog (backlog)
- Todo (todo)

## Task types

- task
- bug

## Milestones

- v0.3 (2026-11-01)
- later (no date)

## Tasks

| ID | Status | Priority | Title |
| --- | --- | --- | --- |
| [MOD-2](MOD-2.md) | Todo | P1 | Child \| pipe |
| [MOD-1](MOD-1.md) | Backlog | - | Parent |
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderFiltersPrefixes(t *testing.T) {
	files, err := Render(fixture(), []string{"mod"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Path, "MOD/") {
			t.Errorf("unexpected file %s", f.Path)
		}
	}
	for _, f := range files {
		if f.Path == "MOD/MOD-2.md" && !strings.Contains(string(f.Content), `related: ["WEB-1"]`) {
			t.Errorf("cross-project relation lost:\n%s", f.Content)
		}
	}
	if _, err := Render(fixture(), []string{"NOPE"}); err == nil || !strings.Contains(err.Error(), "NOPE") {
		t.Errorf("err = %v, want mention of NOPE", err)
	}
}

// Paths are built from the prefix, so one the API would refuse (it could
// climb out of the export directory) stops the render.
func TestRenderRejectsInvalidPrefix(t *testing.T) {
	snap := fixture()
	snap.Projects[0].Prefix = "../x"
	files, err := Render(snap, nil)
	if err == nil || !strings.Contains(err.Error(), "../x") {
		t.Fatalf("err = %v, want mention of ../x", err)
	}
	if files != nil {
		t.Errorf("files = %v, want nil", files)
	}
}

func TestTaskCount(t *testing.T) {
	files, err := Render(fixture(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := TaskCount(files); n != 3 {
		t.Errorf("TaskCount = %d, want 3", n)
	}
}

func TestHeadingsFlattenNewlines(t *testing.T) {
	snap := fixture()
	snap.Projects[1].Name = "Mod\nules"
	snap.Projects[1].Tasks[1].Title = "Par\nent\r\nx"
	m := render(t, snap, nil)
	if !strings.Contains(m["MOD/MOD-1.md"], "\n# Par ent  x\n") {
		t.Errorf("task heading not flattened:\n%s", m["MOD/MOD-1.md"])
	}
	if !strings.HasPrefix(m["MOD/README.md"], "# Mod ules\n") {
		t.Errorf("project heading not flattened:\n%s", m["MOD/README.md"])
	}
}

func TestCellEscapesBackslash(t *testing.T) {
	if got := cell(`a\|b`); got != `a\\\|b` {
		t.Errorf("cell = %q, want %q", got, `a\\\|b`)
	}
}

func TestRenderRejectsInvalidDisplayID(t *testing.T) {
	for _, id := range []string{"../../x", "MOD-1/../x", "mod-2", "WEB-2"} {
		snap := fixture()
		snap.Projects[1].Tasks[0].DisplayID = id
		if _, err := Render(snap, nil); err == nil || !strings.Contains(err.Error(), id) {
			t.Errorf("DisplayID %q: err = %v, want mention of it", id, err)
		}
	}
}

func TestRelatedDeduplicatesKinds(t *testing.T) {
	snap := fixture()
	snap.Relations = append(snap.Relations, model.Relation{TaskAID: "t-web-1", TaskBID: "t-mod-2", Kind: "other"})
	m := render(t, snap, nil)
	if !strings.Contains(m["MOD/MOD-2.md"], `related: ["WEB-1"]`+"\n") {
		t.Errorf("related not deduplicated:\n%s", m["MOD/MOD-2.md"])
	}
}

func TestFrontMatterRejectsUnsupportedType(t *testing.T) {
	if _, err := frontMatter([]kv{{"n", 1}}); err == nil || !strings.Contains(err.Error(), "n") {
		t.Errorf("err = %v, want mention of key n", err)
	}
}

func TestRenderEmptyPrefixesMeansAll(t *testing.T) {
	files, err := Render(fixture(), []string{})
	if err != nil {
		t.Fatal(err)
	}
	all, _ := Render(fixture(), nil)
	if len(files) == 0 || len(files) != len(all) {
		t.Errorf("empty prefixes gave %d files, nil gave %d", len(files), len(all))
	}
}

// A broken project the caller did not ask for must not fail a filtered export.
func TestRenderValidatesOnlySelectedProjects(t *testing.T) {
	snap := fixture()
	snap.Projects[0].Prefix = "../x"
	if _, err := Render(snap, []string{"MOD"}); err != nil {
		t.Fatalf("filtered export failed: %v", err)
	}
	if _, err := Render(snap, nil); err == nil {
		t.Error("unfiltered export accepted an invalid prefix")
	}
}

func TestImagesAreWrittenNextToTheTask(t *testing.T) {
	snap := fixture()
	a := strings.Repeat("a", 64) + ".png"
	b := strings.Repeat("b", 64) + ".jpg"
	task := &snap.Projects[1].Tasks[1]                               // MOD-1
	task.Images = []model.Image{{ID: a, Data: []byte("A")}, {ID: b}} // b has no data
	task.Comments = []model.Comment{{Actor: "me", Body: "c", Images: []model.Image{{ID: a, Data: []byte("A")}}}}
	files, err := Render(snap, []string{"MOD"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = string(f.Content)
	}
	if got["MOD/images/MOD-1/"+a] != "A" {
		t.Errorf("image file missing or wrong: %v", paths(files))
	}
	if _, ok := got["MOD/images/MOD-1/"+b]; ok {
		t.Error("an image without data was written")
	}
	md := got["MOD/MOD-1.md"]
	link := "![" + a + "](images/MOD-1/" + a + ")"
	if strings.Count(md, link) != 2 || !strings.Contains(md, "## Images") || strings.Contains(md, b) {
		t.Errorf("task file:\n%s", md)
	}
	if n := TaskCount(files); n != 2 {
		t.Errorf("TaskCount = %d, want 2 (images are not tasks)", n)
	}
}

func TestImageIDWithPathIsRefused(t *testing.T) {
	snap := fixture()
	snap.Projects[1].Tasks[1].Images = []model.Image{{ID: "../../x.png", Data: []byte("A")}}
	if _, err := Render(snap, nil); err == nil {
		t.Error("a path in an image id was accepted")
	}
}

func TestRelatedSeenFromTaskASide(t *testing.T) {
	m := render(t, fixture(), nil)
	if !strings.Contains(m["WEB/WEB-1.md"], `related: ["MOD-2"]`+"\n") {
		t.Errorf("task_a side not rendered:\n%s", m["WEB/WEB-1.md"])
	}
}

func TestChildrenAndRelatedAreSortedByPrefixThenNumber(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 9, 0, 0, 0, time.UTC)
	mk := func(prefix string, n int64, parent *string) model.TaskSnapshot {
		id := "t-" + strings.ToLower(prefix) + "-" + string(rune(48+n))
		return model.TaskSnapshot{Task: model.Task{
			ID: id, Prefix: prefix, Number: n, DisplayID: prefix + "-" + string(rune(48+n)), Title: id,
			TypeName: "task", StatusName: "Todo", StatusCategory: model.CategoryTodo, Rank: "a0",
			ParentID: parent, CreatedAt: t0, UpdatedAt: t0,
		}}
	}
	parent := "t-mod-1"
	// Children and relations are deliberately listed out of order, with
	// numbers above 9 avoided so single-digit IDs sort the same as numerically.
	mod := model.ProjectSnapshot{
		Project: model.Project{ID: "p-mod", Prefix: "MOD", Name: "Modules"},
		Tasks:   []model.TaskSnapshot{mk("MOD", 1, nil), mk("MOD", 5, &parent), mk("MOD", 2, &parent), mk("MOD", 4, &parent)},
	}
	web := model.ProjectSnapshot{
		Project: model.Project{ID: "p-web", Prefix: "WEB", Name: "Web"},
		Tasks:   []model.TaskSnapshot{mk("WEB", 3, nil), mk("WEB", 1, nil)},
	}
	snap := &model.Snapshot{Version: 1, Projects: []model.ProjectSnapshot{web, mod}, Relations: []model.Relation{
		{TaskAID: "t-mod-1", TaskBID: "t-web-3", Kind: "related"},
		{TaskAID: "t-web-1", TaskBID: "t-mod-1", Kind: "related"},
		{TaskAID: "t-mod-1", TaskBID: "t-mod-4", Kind: "related"},
		{TaskAID: "t-mod-2", TaskBID: "t-mod-1", Kind: "related"},
	}}
	got := render(t, snap, nil)["MOD/MOD-1.md"]
	if !strings.Contains(got, `children: ["MOD-2", "MOD-4", "MOD-5"]`+"\n") {
		t.Errorf("children not sorted:\n%s", got)
	}
	if !strings.Contains(got, `related: ["MOD-2", "MOD-4", "WEB-1", "WEB-3"]`+"\n") {
		t.Errorf("related not sorted by prefix then number:\n%s", got)
	}
}

func TestDirectedRelationsHaveTheirOwnKeys(t *testing.T) {
	mk := func(n int64) model.TaskSnapshot {
		id := fmt.Sprintf("t-mod-%d", n)
		return model.TaskSnapshot{Task: model.Task{ID: id, Prefix: "MOD", Number: n, DisplayID: fmt.Sprintf("MOD-%d", n), Title: "t", TypeName: "task", StatusName: "Todo", StatusCategory: model.CategoryTodo}}
	}
	mod := model.ProjectSnapshot{
		Project: model.Project{ID: "p-mod", Prefix: "MOD", Name: "Modules"},
		Tasks:   []model.TaskSnapshot{mk(1), mk(2), mk(3), mk(4), mk(5)},
	}
	// MOD-1 blocks MOD-2, MOD-3 blocks MOD-1, MOD-1 duplicates MOD-4,
	// MOD-5 duplicates MOD-1 and MOD-1 is related to MOD-5.
	snap := &model.Snapshot{Version: 1, Projects: []model.ProjectSnapshot{mod}, Relations: []model.Relation{
		{TaskAID: "t-mod-1", TaskBID: "t-mod-2", Kind: "blocks"},
		{TaskAID: "t-mod-3", TaskBID: "t-mod-1", Kind: "blocks"},
		{TaskAID: "t-mod-1", TaskBID: "t-mod-4", Kind: "duplicates"},
		{TaskAID: "t-mod-5", TaskBID: "t-mod-1", Kind: "duplicates"},
		{TaskAID: "t-mod-1", TaskBID: "t-mod-5", Kind: "related"},
	}}
	m := render(t, snap, nil)
	got := m["MOD/MOD-1.md"]
	for _, want := range []string{
		`related: ["MOD-5"]` + "\n",
		`blocks: ["MOD-2"]` + "\n",
		`blocked_by: ["MOD-3"]` + "\n",
		`duplicates: ["MOD-4"]` + "\n",
		`duplicated_by: ["MOD-5"]` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// A task without such links keeps the front matter it had before.
	if strings.Contains(m["MOD/MOD-2.md"], "duplicates") || strings.Contains(m["MOD/MOD-2.md"], "blocks:") {
		t.Errorf("MOD-2 has keys for links it does not have:\n%s", m["MOD/MOD-2.md"])
	}
	if !strings.Contains(m["MOD/MOD-2.md"], `blocked_by: ["MOD-1"]`+"\n") || !strings.Contains(m["MOD/MOD-2.md"], `related: []`+"\n") {
		t.Errorf("MOD-2 front matter:\n%s", m["MOD/MOD-2.md"])
	}
}

func TestRenderListsChildrenInOtherProjects(t *testing.T) {
	snap := fixture()
	web := &snap.Projects[0]
	web.Tasks[0].ParentID = sp("t-mod-1")
	web.Tasks[0].ParentDisplayID = sp("MOD-1")
	// The child's project is filtered out, and MOD-1 still lists it.
	got := render(t, snap, []string{"MOD"})["MOD/MOD-1.md"]
	if !strings.Contains(got, `children: ["MOD-2", "WEB-1"]`+"\n") {
		t.Errorf("child in another project missing:\n%s", got)
	}
}

// tasksOnce is a source that fails a test that keeps a task: each one is wiped
// after the callback.
type tasksOnce struct{ snapshot.Source }

func (s tasksOnce) EachTask(fn func(int, *model.TaskSnapshot) error) error {
	return s.Source.EachTask(func(p int, t *model.TaskSnapshot) error {
		c := *t
		err := fn(p, &c)
		c = model.TaskSnapshot{}
		return err
	})
}

func TestRendererWritesTheSameFiles(t *testing.T) {
	for _, prefixes := range [][]string{nil, {"mod", "MOD"}, {"WEB"}} {
		r, err := NewRenderer(tasksOnce{snapshot.FromModel(fixture())}, prefixes)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		if err := r.Each(func(f File) error {
			got[f.Path] = string(f.Content)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if want := render(t, fixture(), prefixes); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: got %v, want %v", prefixes, got, want)
		}
	}
}

func TestRendererStopsAtAnError(t *testing.T) {
	r, err := NewRenderer(snapshot.FromModel(fixture()), nil)
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("disk full")
	if err := r.Each(func(f File) error {
		if strings.HasSuffix(f.Path, "MOD-2.md") {
			return stop
		}
		return nil
	}); !errors.Is(err, stop) {
		t.Errorf("err = %v, want the callback's", err)
	}
}

// What cannot be written is found before the first file is.
func TestNewRendererRejectsBadNames(t *testing.T) {
	for name, edit := range map[string]func(*model.TaskSnapshot){
		"display id": func(s *model.TaskSnapshot) { s.DisplayID = "../x" },
		"image":      func(s *model.TaskSnapshot) { s.Images = []model.Image{{ID: "../x.png", Data: []byte("A")}} },
		"comment image": func(s *model.TaskSnapshot) {
			s.Comments = []model.Comment{{Images: []model.Image{{ID: "../x.png", Data: []byte("A")}}}}
		},
	} {
		snap := fixture()
		edit(&snap.Projects[1].Tasks[1])
		if _, err := NewRenderer(snapshot.FromModel(snap), nil); err == nil || !strings.Contains(err.Error(), "../x") {
			t.Errorf("%s: err = %v, want mention of ../x", name, err)
		}
		if _, err := NewRenderer(snapshot.FromModel(snap), []string{"WEB"}); err != nil {
			t.Errorf("%s: a project that is not exported failed the export: %v", name, err)
		}
	}
}
