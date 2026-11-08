package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

func ptr[T any](v T) *T { return &v }

func mustTask(t *testing.T, s *Store, prefix string, in model.CreateTaskInput) *model.Task {
	t.Helper()
	task, err := s.CreateTask(t.Context(), "tester", prefix, in)
	if err != nil {
		t.Fatalf("CreateTask(%q): %v", in.Title, err)
	}
	return task
}

func mustDisplayID(t *testing.T, s string) model.DisplayID {
	t.Helper()
	id, err := model.ParseDisplayID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustUpdate(t *testing.T, s *Store, id string, in model.UpdateTaskInput) *model.Task {
	t.Helper()
	task, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, id), in)
	if err != nil {
		t.Fatalf("UpdateTask(%s): %v", id, err)
	}
	return task
}

// activityRows returns the activity of a task in insertion order.
func activityRows(t *testing.T, s *Store, id string) []model.Activity {
	t.Helper()
	d, err := s.GetTask(t.Context(), mustDisplayID(t, id))
	if err != nil {
		t.Fatalf("GetTask(%s): %v", id, err)
	}
	return d.Activity
}

func strVal(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestCreateTaskDefaultsAndNumbering(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "first"})
	b := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "second"})
	if a.Number != 1 || b.Number != 2 || a.DisplayID != "MOD-1" || b.DisplayID != "MOD-2" {
		t.Errorf("numbers/IDs = %d %s, %d %s", a.Number, a.DisplayID, b.Number, b.DisplayID)
	}
	if a.TypeName != "Task" || a.StatusName != "Backlog" || a.StatusCategory != model.CategoryBacklog {
		t.Errorf("defaults: type %q status %q (%s)", a.TypeName, a.StatusName, a.StatusCategory)
	}
	if a.Priority != nil || a.Body != nil || a.ParentID != nil || a.MilestoneID != nil || a.CompletedAt != nil {
		t.Errorf("optional fields not nil: %+v", a)
	}
	if a.Rank >= b.Rank {
		t.Errorf("rank %q should sort before %q", a.Rank, b.Rank)
	}
	acts := activityRows(t, s, "MOD-1")
	if len(acts) != 1 || acts[0].Field != "created" || acts[0].OldValue != nil || acts[0].NewValue != nil {
		t.Errorf("activity = %+v, want one created row", acts)
	}
	var typ, payload string
	if err := s.DB().QueryRow(`SELECT type, payload FROM events WHERE task_id = ?`, a.ID).Scan(&typ, &payload); err != nil {
		t.Fatalf("event: %v", err)
	}
	if typ != "task.created" || payload != `{"display_id":"MOD-1"}` {
		t.Errorf("event = %s %s", typ, payload)
	}
}

func TestCreateTaskNumbersNotReused(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	if b := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"}); b.DisplayID != "MOD-2" {
		t.Errorf("display id = %s, want MOD-2", b.DisplayID)
	}
}

func TestCreateTaskInvalidInputs(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustProject(t, s, "OTH")
	other := mustTask(t, s, "OTH", model.CreateTaskInput{Title: "other"})
	cases := map[string]model.CreateTaskInput{
		"empty title":     {Title: ""},
		"blank title":     {Title: "   "},
		"unknown type":    {Title: "x", Type: ptr("Nope")},
		"bad priority":    {Title: "x", Priority: ptr("P9")},
		"bad position":    {Title: "x", Position: "middle"},
		"unknown ms":      {Title: "x", Milestone: ptr("nope")},
		"missing parent":  {Title: "x", Parent: ptr("MOD-99")},
		"other proj par.": {Title: "x", Parent: ptr(other.DisplayID)},
		"garbage parent":  {Title: "x", Parent: ptr("???")},
	}
	for name, in := range cases {
		if _, err := s.CreateTask(t.Context(), "tester", "MOD", in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.CreateTask(t.Context(), "tester", "NOPE", model.CreateTaskInput{Title: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project err = %v, want ErrNotFound", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT next_task_number FROM projects WHERE prefix = 'MOD'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("next_task_number = %d, err %v; failed creates must not consume numbers", n, err)
	}
}

func TestCreateTaskPositionTop(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	b := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	c := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c", Position: "top"})
	if c.Rank >= a.Rank || a.Rank >= b.Rank {
		t.Errorf("ranks c=%q a=%q b=%q, want c < a < b", c.Rank, a.Rank, b.Rank)
	}
	d := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "d", Position: "bottom"})
	if d.Rank <= b.Rank {
		t.Errorf("bottom rank %q should be after %q", d.Rank, b.Rank)
	}
}

func TestCreateTaskUnknownStatusName(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	_, err := s.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Nope")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestCreateTaskInFinishedStatusSetsCompletedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("done"), Priority: ptr("P1"), Body: ptr("text")})
	if task.CompletedAt == nil || task.StatusName != "Done" {
		t.Errorf("completed_at %v status %q", task.CompletedAt, task.StatusName)
	}
	if task.Priority == nil || *task.Priority != model.P1 || task.Body == nil || *task.Body != "text" {
		t.Errorf("priority/body = %v / %v", task.Priority, task.Body)
	}
}

func TestUpdateTaskStatusSetsCompletedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Todo")})

	done := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Status: ptr("Done")})
	if done.CompletedAt == nil {
		t.Fatal("completed_at not set after moving to Done")
	}
	first := *done.CompletedAt
	// Done -> Canceled stays finished, so completed_at is untouched.
	canceled := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Status: ptr("Canceled")})
	if canceled.CompletedAt == nil || !canceled.CompletedAt.Equal(first) {
		t.Errorf("completed_at = %v, want unchanged %v", canceled.CompletedAt, first)
	}
	back := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Status: ptr("Todo")})
	if back.CompletedAt != nil {
		t.Errorf("completed_at = %v, want nil after leaving Done", back.CompletedAt)
	}

	var found bool
	for _, a := range activityRows(t, s, "MOD-1") {
		if a.Field == "status" && strVal(a.OldValue) == "Todo" && strVal(a.NewValue) == "Done" {
			found = true
		}
	}
	if !found {
		t.Errorf("no status activity Todo -> Done in %+v", activityRows(t, s, "MOD-1"))
	}
}

func TestUpdateTaskActivityValuesAndEvent(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "parent"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "old title", Priority: ptr("P3")})
	mustUpdate(t, s, "MOD-2", model.UpdateTaskInput{
		Title:    ptr("new title"),
		Type:     ptr("Feature"),
		Priority: ptr("P0"),
		Parent:   ptr("mod-1"),
	})
	got := map[string][2]string{}
	for _, a := range activityRows(t, s, "MOD-2") {
		got[a.Field] = [2]string{strVal(a.OldValue), strVal(a.NewValue)}
	}
	want := map[string][2]string{
		"created":  {"<nil>", "<nil>"},
		"title":    {"old title", "new title"},
		"type":     {"Task", "Feature"},
		"priority": {"P3", "P0"},
		"parent":   {"<nil>", "MOD-1"},
	}
	if len(got) != len(want) {
		t.Errorf("activity = %v, want %v", got, want)
	}
	for f, w := range want {
		if got[f] != w {
			t.Errorf("activity[%s] = %v, want %v", f, got[f], w)
		}
	}

	var payload string
	err := s.DB().QueryRow(`SELECT payload FROM events WHERE type = 'task.updated'`).Scan(&payload)
	if err != nil {
		t.Fatalf("event: %v", err)
	}
	var p struct {
		DisplayID string   `json:"display_id"`
		Fields    []string `json:"fields"`
	}
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		t.Fatal(err)
	}
	if p.DisplayID != "MOD-2" || len(p.Fields) != 4 {
		t.Errorf("payload = %s", payload)
	}

	// Clearing parent and priority records the old values and nil.
	mustUpdate(t, s, "MOD-2", model.UpdateTaskInput{ClearParent: true, ClearPriority: true})
	acts := activityRows(t, s, "MOD-2")
	cleared := map[string]string{}
	for _, a := range acts[len(acts)-2:] {
		cleared[a.Field] = strVal(a.OldValue) + "->" + strVal(a.NewValue)
	}
	if cleared["priority"] != "P0-><nil>" || cleared["parent"] != "MOD-1-><nil>" {
		t.Errorf("cleared activity = %v", cleared)
	}
}

func TestUpdateTaskNoChangeWritesNothing(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	a := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	b := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("x"), Status: ptr("backlog")})
	if !b.UpdatedAt.Equal(a.UpdatedAt) || len(activityRows(t, s, "MOD-1")) != 1 {
		t.Errorf("no-op update changed state: updated %v -> %v", a.UpdatedAt, b.UpdatedAt)
	}
}

func TestUpdateTaskMilestoneAndClear(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustProject(t, s, "MOD")
	now := nowString()
	if _, err := s.DB().Exec(
		`INSERT INTO milestones (id, project_id, name, rank, created_at, updated_at) VALUES ('m1', ?, 'v1', 'a0', ?, ?)`,
		p.ID, now, now); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	got := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Milestone: ptr("V1")})
	if got.MilestoneName == nil || *got.MilestoneName != "v1" {
		t.Fatalf("milestone = %v", got.MilestoneName)
	}
	got = mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ClearMilestone: true})
	if got.MilestoneID != nil {
		t.Errorf("milestone not cleared: %v", got.MilestoneID)
	}
	acts := activityRows(t, s, "MOD-1")
	last := acts[len(acts)-1]
	if last.Field != "milestone" || strVal(last.OldValue) != "v1" || last.NewValue != nil {
		t.Errorf("last activity = %+v", last)
	}
}

func TestUpdateTaskInvalidInputs(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	cases := map[string]model.UpdateTaskInput{
		"blank title":         {Title: ptr(" ")},
		"bad priority":        {Priority: ptr("high")},
		"unknown status":      {Status: ptr("Nope")},
		"unknown type":        {Type: ptr("Nope")},
		"unknown milestone":   {Milestone: ptr("Nope")},
		"self parent":         {Parent: ptr("MOD-1")},
		"clear and set body":  {Body: ptr("b"), ClearBody: true},
		"clear and set prio":  {Priority: ptr("P1"), ClearPriority: true},
		"clear and set par.":  {Parent: ptr("MOD-1"), ClearParent: true},
		"clear and set mile.": {Milestone: ptr("v1"), ClearMilestone: true},
	}
	for name, in := range cases {
		if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-1"), in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-9"), model.UpdateTaskInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing task err = %v, want ErrNotFound", err)
	}
}

func TestUpdateTaskParentCycleRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "A"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "B", Parent: ptr("MOD-1")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "C", Parent: ptr("MOD-2")})

	for _, parent := range []string{"MOD-2", "MOD-3"} {
		_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Parent: ptr(parent)})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("parent %s err = %v, want ErrInvalid", parent, err)
		}
	}
	a, _ := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	b, _ := s.GetTask(t.Context(), mustDisplayID(t, "MOD-2"))
	if a.ParentID != nil || b.ParentDisplayID == nil || *b.ParentDisplayID != "MOD-1" {
		t.Errorf("tasks changed: A parent %v, B parent %v", a.ParentID, b.ParentDisplayID)
	}
}

func TestUpdateTaskParentOtherProjectRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustProject(t, s, "OTH")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "OTH", model.CreateTaskInput{Title: "b"})
	_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Parent: ptr("OTH-1")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestUpdateTaskExpectedUpdatedAtConflict(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})

	stale := task.UpdatedAt.Add(-time.Nanosecond)
	_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-1"),
		model.UpdateTaskInput{Title: ptr("y"), ExpectedUpdatedAt: &stale})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale err = %v, want ErrConflict", err)
	}
	got := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("y"), ExpectedUpdatedAt: &task.UpdatedAt})
	if got.Title != "y" {
		t.Errorf("title = %q", got.Title)
	}
}

func TestUpdateTaskBodyActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	got := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Body: ptr("hello")})
	if got.Body == nil || *got.Body != "hello" {
		t.Fatalf("body = %v", got.Body)
	}
	rows := fieldRows(t, s, "MOD-1", "body")
	if len(rows) != 1 {
		t.Fatalf("body activity rows = %d, want 1", len(rows))
	}
	if rows[0].OldValue != nil || strVal(rows[0].NewValue) != "hello" {
		t.Errorf("body activity = %v -> %v, want nil -> hello", rows[0].OldValue, rows[0].NewValue)
	}
	if got := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ClearBody: true}); got.Body != nil {
		t.Errorf("body after clear = %v", got.Body)
	}
}

func TestUpdateTaskFoldedBodyKeepsFirstOldValue(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Body: ptr("start")})
	for _, body := range []string{"start1", "start12"} {
		mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Body: ptr(body)})
	}
	rows := fieldRows(t, s, "MOD-1", "body")
	if len(rows) != 1 {
		t.Fatalf("body rows = %d, want 1", len(rows))
	}
	if strVal(rows[0].OldValue) != "start" || strVal(rows[0].NewValue) != "start12" {
		t.Errorf("row = %s -> %s, want start -> start12", strVal(rows[0].OldValue), strVal(rows[0].NewValue))
	}
}

func TestUpdateTaskFoldedBodyRevertLeavesNoRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Body: ptr("start")})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Body: ptr("start!")})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Body: ptr("start")})
	if rows := fieldRows(t, s, "MOD-1", "body"); len(rows) != 0 {
		t.Errorf("body rows = %d, want 0", len(rows))
	}
}

func TestUpdateTaskFoldedBodyRevertFromEmptyLeavesNoRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Body: ptr("a")})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ClearBody: true})
	if rows := fieldRows(t, s, "MOD-1", "body"); len(rows) != 0 {
		t.Errorf("body rows = %d, want 0", len(rows))
	}
}

func TestDeleteTaskWithChildrenRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "parent"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "child", Parent: ptr("MOD-1")})
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-1")); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-2")); err != nil {
		t.Fatalf("delete child: %v", err)
	}
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatalf("delete parent after child: %v", err)
	}
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-1")); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestDeleteTaskRemovesActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("y")})
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM activity WHERE task_id = ?`, task.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("activity rows = %d, err %v; want 0", n, err)
	}
	var payload sql.NullString
	err := s.DB().QueryRow(`SELECT payload FROM events WHERE type = 'task.deleted' AND task_id = ?`, task.ID).Scan(&payload)
	if err != nil || !payload.Valid {
		t.Errorf("task.deleted event missing: %v", err)
	}
}

func TestGetTaskDetailIncludesParentAndChildren(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "root"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "mid", Parent: ptr("MOD-1")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "leaf2", Parent: ptr("MOD-2")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "leaf1", Parent: ptr("MOD-2"), Position: "top"})

	d, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-2"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Parent == nil || d.Parent.DisplayID != "MOD-1" {
		t.Errorf("parent = %+v", d.Parent)
	}
	if len(d.Children) != 2 || d.Children[0].Title != "leaf1" || d.Children[1].Title != "leaf2" {
		t.Errorf("children = %+v, want leaf1, leaf2 by rank", d.Children)
	}
	if d.Related == nil || d.Comments == nil || d.Activity == nil {
		t.Errorf("slices must be non-nil: %+v", d)
	}
	if _, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-99")); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing err = %v, want ErrNotFound", err)
	}
}

func TestDeleteTaskRemovesComments(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	if _, err := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "note"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTask(t.Context(), "tester", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM comments WHERE task_id = ?`, task.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("comment rows = %d, err %v; want 0", n, err)
	}
}

// eventRow returns the actor and payload of the latest event of a type.
func eventRow(t *testing.T, s *Store, typ string) (actor, payload string) {
	t.Helper()
	err := s.DB().QueryRow(`SELECT actor, payload FROM events WHERE type = ? ORDER BY id DESC LIMIT 1`, typ).Scan(&actor, &payload)
	if err != nil {
		t.Fatalf("event %s: %v", typ, err)
	}
	return actor, payload
}

func TestEventsCarryActor(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	p, err := s.CreateProject(ctx, "owner", model.CreateProjectInput{Prefix: "MOD", Name: "Mod"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, "agent-a", "MOD", model.CreateTaskInput{Title: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveTask(ctx, "agent-m", mustDisplayID(t, "MOD-1"), model.MoveInput{Position: ptr("top")}); err != nil {
		t.Fatal(err)
	}
	m, err := s.CreateMilestone(ctx, "planner", "MOD", model.CreateMilestoneInput{Name: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	ty, err := s.CreateTaskType(ctx, "admin", "MOD", model.CreateTypeInput{Name: "Bug"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTaskType(ctx, "admin2", ty.ID, model.UpdateTypeInput{Name: ptr("Defect")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTaskType(ctx, "admin3", ty.ID, nil); err != nil {
		t.Fatal(err)
	}
	st, err := s.CreateStatus(ctx, "admin", "MOD", model.CreateStatusInput{Name: "Review", Category: model.CategoryInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateStatus(ctx, "admin2", st.ID, model.UpdateStatusInput{Name: ptr("Reviewing")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteStatus(ctx, "admin3", st.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTask(ctx, "agent-d", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ typ, actor, payload string }{
		{"project.created", "owner", `{"prefix":"MOD"}`},
		{"task.created", "agent-a", `{"display_id":"MOD-1"}`},
		{"task.moved", "agent-m", `{"display_id":"MOD-1"}`},
		{"task.deleted", "agent-d", `{"display_id":"MOD-1"}`},
		{"milestone.created", "planner", `{"id":"` + m.ID + `","name":"v1"}`},
		{"task_type.created", "admin", `{"id":"` + ty.ID + `","name":"Bug"}`},
		{"task_type.updated", "admin2", `{"id":"` + ty.ID + `","name":"Defect"}`},
		{"task_type.deleted", "admin3", `{"id":"` + ty.ID + `","name":"Defect"}`},
		{"status.created", "admin", `{"id":"` + st.ID + `","name":"Review"}`},
		{"status.updated", "admin2", `{"id":"` + st.ID + `","name":"Reviewing"}`},
		{"status.deleted", "admin3", `{"id":"` + st.ID + `","name":"Reviewing"}`},
	} {
		actor, payload := eventRow(t, s, tc.typ)
		if actor != tc.actor || payload != tc.payload {
			t.Errorf("%s = actor %q payload %s, want %q %s", tc.typ, actor, payload, tc.actor, tc.payload)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE project_id = ? AND actor = ''`, p.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("events without actor = %d, err %v", n, err)
	}
}

// eventTypes returns the event types of a task in insertion order.
func eventTypes(t *testing.T, s *Store, taskID string) []string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT type FROM events WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var typ string
		if err := rows.Scan(&typ); err != nil {
			t.Fatal(err)
		}
		out = append(out, typ)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUpdateTaskWithBeforeMovesAndChangesField(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MOD", 3)
	got := mustUpdate(t, s, "MOD-3", model.UpdateTaskInput{Priority: ptr("P0"), Before: ptr("MOD-1")})
	assertOrder(t, taskOrder(t, s, "MOD"), "MOD-3", "MOD-1", "MOD-2")
	if got.Priority == nil || *got.Priority != "P0" {
		t.Fatalf("priority = %v, want P0", got.Priority)
	}
	types := eventTypes(t, s, got.ID)
	want := []string{"task.created", "task.updated", "task.moved"}
	if len(types) != len(want) {
		t.Fatalf("events = %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("events = %v, want %v", types, want)
		}
	}
}

func TestUpdateTaskPositionOnlyMoves(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MOD", 3)
	// Backdate the stored value instead of sleeping: the store has no clock to
	// inject, and a stored past value makes the comparison deterministic.
	past := formatTime(time.Now().Add(-time.Hour))
	if _, err := s.db.ExecContext(t.Context(), `UPDATE tasks SET updated_at = ? WHERE id = (SELECT t.id FROM tasks t JOIN projects p ON p.id = t.project_id WHERE p.prefix = 'MOD' AND t.number = 1)`, past); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	got := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Position: ptr("bottom")})
	assertOrder(t, taskOrder(t, s, "MOD"), "MOD-2", "MOD-3", "MOD-1")
	if !got.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated_at = %v, want after %v", got.UpdatedAt, before.UpdatedAt)
	}
	types := eventTypes(t, s, got.ID)
	if len(types) != 2 || types[0] != "task.created" || types[1] != "task.moved" {
		t.Fatalf("events = %v, want [task.created task.moved]", types)
	}
}

func TestUpdateTaskMoveValidation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MOD", 3)
	seedTasks(t, s, "OTH", 1)
	tests := []struct {
		name string
		in   model.UpdateTaskInput
	}{
		{"two anchors", model.UpdateTaskInput{After: ptr("MOD-1"), Before: ptr("MOD-2")}},
		{"before self", model.UpdateTaskInput{Before: ptr("MOD-3")}},
		{"bad position", model.UpdateTaskInput{Position: ptr("middle")}},
		{"anchor in another project", model.UpdateTaskInput{After: ptr("OTH-1")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-3"), tt.in)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestUpdateTaskInvalidFieldLeavesRankUnchanged(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MOD", 3)
	ranks := taskRanks(t, s, "MOD")
	_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-3"),
		model.UpdateTaskInput{Status: ptr("Nope"), Before: ptr("MOD-1")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if got := taskRanks(t, s, "MOD"); !maps.Equal(got, ranks) {
		t.Fatalf("ranks = %v, want %v", got, ranks)
	}
}

func TestUpdateTaskConflictWithMoveLeavesRank(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MOD", 3)
	ranks := taskRanks(t, s, "MOD")
	stale := time.Now().Add(-time.Hour)
	_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-3"),
		model.UpdateTaskInput{Position: ptr("top"), ExpectedUpdatedAt: &stale})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if got := taskRanks(t, s, "MOD"); !maps.Equal(got, ranks) {
		t.Fatalf("ranks = %v, want %v", got, ranks)
	}
}

// The anchor is resolved after the field UPDATE, so a bad anchor has to roll
// that UPDATE back too.
func TestUpdateTaskBadAnchorRollsBackField(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedTasks(t, s, "MOD", 3)
	ranks := taskRanks(t, s, "MOD")
	_, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-3"),
		model.UpdateTaskInput{Priority: ptr("P0"), After: ptr("MOD-99")})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	got, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-3"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Priority != nil {
		t.Fatalf("priority = %v, want nil", *got.Priority)
	}
	if after := taskRanks(t, s, "MOD"); !maps.Equal(after, ranks) {
		t.Fatalf("ranks = %v, want %v", after, ranks)
	}
}

func fieldRows(t *testing.T, s *Store, id, field string) []model.Activity {
	t.Helper()
	var out []model.Activity
	for _, a := range activityRows(t, s, id) {
		if a.Field == field {
			out = append(out, a)
		}
	}
	return out
}

func TestUpdateTaskFoldsRapidTitleEdits(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	for _, title := range []string{"ab", "abc", "abcd"} {
		mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr(title)})
	}
	rows := fieldRows(t, s, "MOD-1", "title")
	if len(rows) != 1 {
		t.Fatalf("title rows = %d, want 1", len(rows))
	}
	if strVal(rows[0].OldValue) != "a" || strVal(rows[0].NewValue) != "abcd" {
		t.Errorf("row = %s -> %s, want a -> abcd", strVal(rows[0].OldValue), strVal(rows[0].NewValue))
	}
}

func TestUpdateTaskFoldedTitleRevertLeavesNoRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("ab")})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("a")})
	if rows := fieldRows(t, s, "MOD-1", "title"); len(rows) != 0 {
		t.Errorf("title rows = %d, want 0", len(rows))
	}
}

func TestUpdateTaskFoldsRapidBodyEdits(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	for _, body := range []string{"h", "he", "hel"} {
		mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Body: ptr(body)})
	}
	if rows := fieldRows(t, s, "MOD-1", "body"); len(rows) != 1 {
		t.Errorf("body rows = %d, want 1", len(rows))
	}
}

// Not parallel: it rewrites the package variable activityMergeWindow, which
// every parallel test reads through UpdateTask. Serial tests finish before
// paused parallel ones resume, so the rewrite never overlaps them.
func TestUpdateTaskDoesNotFoldAcrossOtherChangesActorsOrWindow(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("b")})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Priority: ptr("P1")})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("c")})
	if _, err := s.UpdateTask(t.Context(), "other", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Title: ptr("d")}); err != nil {
		t.Fatal(err)
	}
	if rows := fieldRows(t, s, "MOD-1", "title"); len(rows) != 3 {
		t.Errorf("title rows = %d, want 3", len(rows))
	}
	old := activityMergeWindow
	activityMergeWindow = 0
	t.Cleanup(func() { activityMergeWindow = old })
	time.Sleep(2 * time.Millisecond)
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("e")})
	if rows := fieldRows(t, s, "MOD-1", "title"); len(rows) != 4 {
		t.Errorf("title rows after window = %d, want 4", len(rows))
	}
}
