package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// moveSetup makes AAA with two tasks and BBB with three, so a task moved from
// AAA to BBB becomes BBB-4.
func moveSetup(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	seedTasks(t, s, "AAA", 2)
	seedTasks(t, s, "BBB", 3)
	return s
}

func mustMove(t *testing.T, s *Store, id, project string) *model.MoveTaskToProjectResult {
	t.Helper()
	res, err := s.MoveTaskToProject(t.Context(), "tester", mustDisplayID(t, id), model.MoveTaskToProjectInput{Project: project})
	if err != nil {
		t.Fatalf("MoveTaskToProject(%s, %s): %v", id, project, err)
	}
	return res
}

func TestMoveTaskToProjectRenumbersAndKeepsOldID(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	before, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddComment(t.Context(), "tester", mustDisplayID(t, "AAA-1"), model.CreateCommentInput{Body: "note"}); err != nil {
		t.Fatal(err)
	}
	res := mustMove(t, s, "aaa-1", "bbb")
	if res.Task.DisplayID != "BBB-4" || res.OldDisplayID != "AAA-1" || res.Task.ID != before.ID {
		t.Fatalf("result = %s (old %s, id %s), want BBB-4 (old AAA-1, id %s)", res.Task.DisplayID, res.OldDisplayID, res.Task.ID, before.ID)
	}
	if len(res.Changes) != 0 {
		t.Fatalf("changes = %+v, want none between default projects", res.Changes)
	}
	// The old ID resolves to the moved task, with its comment.
	d, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-1"))
	if err != nil || d.DisplayID != "BBB-4" || len(d.Comments) != 1 {
		t.Fatalf("GetTask(AAA-1) = %+v, %v", d, err)
	}
	if got := taskOrder(t, s, "BBB"); !slices.Equal(got, []string{"BBB-1", "BBB-2", "BBB-3", "BBB-4"}) {
		t.Fatalf("BBB order = %v, want the moved task last", got)
	}
	// The next new task in BBB gets 5, and AAA never reuses 1.
	if got := mustTask(t, s, "BBB", model.CreateTaskInput{Title: "next"}); got.DisplayID != "BBB-5" {
		t.Fatalf("next BBB task = %s, want BBB-5", got.DisplayID)
	}
	if got := mustTask(t, s, "AAA", model.CreateTaskInput{Title: "next"}); got.DisplayID != "AAA-3" {
		t.Fatalf("next AAA task = %s, want AAA-3", got.DisplayID)
	}
	var found bool
	for _, a := range d.Activity {
		if a.Field == "project" && derefStr(a.OldValue) == "AAA-1" && derefStr(a.NewValue) == "BBB-4" {
			found = true
		}
	}
	if !found {
		t.Fatalf("activity = %+v, want a project entry AAA-1 -> BBB-4", d.Activity)
	}
}

func TestMoveTaskToProjectTwiceKeepsBothAliases(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	seedTasks(t, s, "CCC", 0)
	mustMove(t, s, "AAA-1", "BBB")
	res := mustMove(t, s, "BBB-4", "CCC")
	if res.Task.DisplayID != "CCC-1" {
		t.Fatalf("second move = %s, want CCC-1", res.Task.DisplayID)
	}
	for _, id := range []string{"AAA-1", "BBB-4", "CCC-1"} {
		d, err := s.GetTask(t.Context(), mustDisplayID(t, id))
		if err != nil || d.DisplayID != "CCC-1" {
			t.Fatalf("GetTask(%s) = %v, %v", id, d, err)
		}
	}
	// Moving back gets a new number; the old one stays an alias.
	back := mustMove(t, s, "AAA-1", "AAA")
	if back.Task.DisplayID != "AAA-3" {
		t.Fatalf("move back = %s, want AAA-3", back.Task.DisplayID)
	}
	if _, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-9")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown number: err = %v, want ErrNotFound", err)
	}
}

func TestMoveTaskToProjectMapsFields(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	ctx := t.Context()
	// AAA has a type, a status and labels BBB lacks, and a milestone.
	if _, err := s.CreateTaskType(ctx, "tester", "AAA", model.CreateTypeInput{Name: "Bug"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStatus(ctx, "tester", "AAA", model.CreateStatusInput{Name: "Doing", Category: model.CategoryInProgress}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStatus(ctx, "tester", "BBB", model.CreateStatusInput{Name: "Started", Category: model.CategoryInProgress}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"AAA", "BBB"} {
		if _, err := s.CreateLabel(ctx, "tester", p, model.CreateLabelInput{Name: "shared"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateLabel(ctx, "tester", "AAA", model.CreateLabelInput{Name: "only-aaa"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMilestone(ctx, "tester", "AAA", model.CreateMilestoneInput{Name: "v1"}); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, s, "AAA-1", model.UpdateTaskInput{Type: ptr("Bug"), Status: ptr("Doing"), Priority: ptr("P1"),
		Milestone: ptr("v1"), Labels: &[]string{"shared", "only-aaa"}})

	res := mustMove(t, s, "AAA-1", "BBB")
	got := res.Task
	// Bug falls back to BBB's default type; Doing to BBB's first in_progress status.
	def, err := s.GetTask(ctx, mustDisplayID(t, "BBB-1"))
	if err != nil {
		t.Fatal(err)
	}
	if got.TypeName != def.TypeName {
		t.Errorf("type = %s, want the default %s", got.TypeName, def.TypeName)
	}
	if got.StatusName != "In Progress" || got.StatusCategory != model.CategoryInProgress {
		t.Errorf("status = %s (%s), want In Progress", got.StatusName, got.StatusCategory)
	}
	if got.MilestoneID != nil {
		t.Errorf("milestone = %v, want cleared", *got.MilestoneName)
	}
	if got.Priority == nil || *got.Priority != "P1" {
		t.Errorf("priority = %v, want P1", got.Priority)
	}
	if len(got.Labels) != 1 || got.Labels[0].Name != "shared" {
		t.Errorf("labels = %+v, want only shared (BBB's)", got.Labels)
	}
	fields := map[string]model.MoveChange{}
	for _, c := range res.Changes {
		fields[c.Field] = c
	}
	if c := fields["type"]; derefStr(c.Old) != "Bug" || derefStr(c.New) != def.TypeName {
		t.Errorf("type change = %+v", c)
	}
	if c := fields["status"]; derefStr(c.Old) != "Doing" || derefStr(c.New) != "In Progress" {
		t.Errorf("status change = %+v", c)
	}
	if c := fields["milestone"]; derefStr(c.Old) != "v1" || c.New != nil {
		t.Errorf("milestone change = %+v", c)
	}
	if c := fields["labels"]; derefStr(c.Old) != "only-aaa, shared" || derefStr(c.New) != "shared" {
		t.Errorf("labels change = %+v", c)
	}
	d, err := s.GetTask(ctx, mustDisplayID(t, "BBB-4"))
	if err != nil {
		t.Fatal(err)
	}
	logged := map[string]bool{}
	for _, a := range d.Activity {
		logged[a.Field] = true
	}
	for _, f := range []string{"project", "type", "status", "milestone", "labels"} {
		if !logged[f] {
			t.Errorf("no %s activity in %+v", f, d.Activity)
		}
	}
}

func TestMoveTaskToProjectStatusFallsBackToDefault(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	mustUpdate(t, s, "AAA-1", model.UpdateTaskInput{Status: ptr("Waiting")})
	// BBB has no waiting status at all.
	if _, err := s.DB().Exec(`DELETE FROM statuses WHERE category = 'waiting'
		AND project_id = (SELECT id FROM projects WHERE prefix = 'BBB')`); err != nil {
		t.Fatal(err)
	}
	got := mustMove(t, s, "AAA-1", "BBB").Task
	if got.StatusName != "Backlog" {
		t.Fatalf("status = %s, want the default Backlog", got.StatusName)
	}
}

func TestMoveTaskToProjectKeepsDoneAndCompletedAt(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	done := mustUpdate(t, s, "AAA-1", model.UpdateTaskInput{Status: ptr("Done")})
	got := mustMove(t, s, "AAA-1", "BBB").Task
	if got.StatusName != "Done" || got.CompletedAt == nil || !got.CompletedAt.Equal(*done.CompletedAt) {
		t.Fatalf("moved done task = %s, completed %v (was %v)", got.StatusName, got.CompletedAt, done.CompletedAt)
	}
}

func TestMoveTaskToProjectRefusals(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	ctx := t.Context()
	seedTasks(t, s, "OLD", 0)
	if _, err := s.UpdateProject(ctx, "tester", "OLD", model.UpdateProjectInput{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// AAA-6 has a pull request, AAA-7 a branch, AAA-8 an agent session, AAA-9
	// a running refinement. A parent, children and blocks links no longer
	// refuse a move (TestMoveTaskKeepsParentChildrenAndBlocks).
	for i := 3; i <= 9; i++ {
		mustTask(t, s, "AAA", model.CreateTaskInput{Title: "x"})
	}
	if _, err := s.LinkPullRequest(ctx, "tester", mustDisplayID(t, "AAA-6"),
		model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordBranch(ctx, "tester", mustDisplayID(t, "AAA-7"), model.RecordBranchInput{Branch: "topic"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAgentSession(ctx, "tester", mustDisplayID(t, "AAA-8"), model.NewAgentSession{ConversationID: "c"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartRefinement(ctx, "tester", mustDisplayID(t, "AAA-9")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id, project string
		want        error
	}{
		{"AAA-1", "AAA", ErrInvalid},
		{"AAA-1", "OLD", ErrInvalid},
		{"AAA-1", "NOPE", ErrInvalid},
		{"AAA-1", "", ErrInvalid},
		{"AAA-6", "BBB", ErrInvalid},
		{"AAA-7", "BBB", ErrInvalid},
		{"AAA-8", "BBB", ErrInvalid},
		{"AAA-9", "BBB", ErrConflict},
		{"AAA-99", "BBB", ErrNotFound},
	}
	for _, c := range cases {
		_, err := s.MoveTaskToProject(ctx, "tester", mustDisplayID(t, c.id), model.MoveTaskToProjectInput{Project: c.project})
		if !errors.Is(err, c.want) {
			t.Errorf("move %s to %q: err = %v, want %v", c.id, c.project, err, c.want)
		}
	}
	// Nothing moved.
	if got := taskOrder(t, s, "BBB"); len(got) != 3 {
		t.Fatalf("BBB tasks = %v, want the original three", got)
	}
}

func TestMoveTaskToProjectKeepsRelatedLinks(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	if err := s.LinkTasks(t.Context(), "tester", mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), "related"); err != nil {
		t.Fatal(err)
	}
	mustMove(t, s, "AAA-1", "BBB")
	rel, err := s.ListRelated(t.Context(), mustDisplayID(t, "AAA-2"))
	if err != nil || len(rel) != 1 || rel[0].DisplayID != "BBB-4" {
		t.Fatalf("related of AAA-2 = %+v, %v", rel, err)
	}
}

func TestOldIDResolvesInRelatedToParentAndSearch(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	ctx := t.Context()
	mustMove(t, s, "AAA-1", "BBB")
	// related_to and parent name the task by its old ID while creating in BBB.
	got, err := s.CreateTask(ctx, "tester", "BBB", model.CreateTaskInput{Title: "follow-up",
		RelatedTo: []string{"AAA-1"}, Parent: ptr("AAA-1")})
	if err != nil {
		t.Fatal(err)
	}
	if got.ParentDisplayID == nil || *got.ParentDisplayID != "BBB-4" {
		t.Fatalf("parent = %v, want BBB-4", got.ParentDisplayID)
	}
	rel, err := s.ListRelated(ctx, mustDisplayID(t, got.DisplayID))
	if err != nil || len(rel) != 1 || rel[0].DisplayID != "BBB-4" {
		t.Fatalf("related = %+v, %v", rel, err)
	}
	hits, err := s.SearchTasks(ctx, "AAA-1", 0)
	if err != nil || len(hits) != 1 || hits[0].Task.DisplayID != "BBB-4" {
		t.Fatalf("search AAA-1 = %+v, %v", hits, err)
	}
	page, err := s.ListTasks(ctx, model.ListOptions{Query: "parent:AAA-1"})
	if err != nil || len(page.Items) != 1 || page.Items[0].DisplayID != got.DisplayID {
		t.Fatalf("parent:AAA-1 = %+v, %v", page, err)
	}
}

func TestTaskProjectFollowsTheMove(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	mustMove(t, s, "AAA-1", "BBB")
	p, err := s.TaskProject(t.Context(), mustDisplayID(t, "AAA-1"))
	if err != nil || p.Prefix != "BBB" {
		t.Fatalf("TaskProject(AAA-1) = %v, %v; want BBB", p, err)
	}
	if _, err := s.TaskProject(t.Context(), mustDisplayID(t, "AAA-9")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: err = %v, want ErrNotFound", err)
	}
}

// The chats about a task follow it, so its Ask tab keeps them (repoless chat
// design 3.6). Other chats of the project stay.
func TestMoveTaskToProjectTakesItsChats(t *testing.T) {
	t.Parallel()
	s := moveSetup(t)
	about, err := s.CreateAgentChat(t.Context(), "owner", "AAA", model.NewAgentChat{ConversationID: "c1", Prompt: "about it", Task: "AAA-1"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.CreateAgentChat(t.Context(), "owner", "AAA", model.NewAgentChat{ConversationID: "c2", Prompt: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	res := mustMove(t, s, "AAA-1", "BBB")
	if res.Task.DisplayID != "BBB-4" {
		t.Fatalf("moved to %s", res.Task.DisplayID)
	}
	chats, err := s.ListAgentChats(t.Context(), "BBB", "BBB-4")
	if err != nil || len(chats) != 1 || chats[0].ID != about.ID || chats[0].Task != "BBB-4" {
		t.Fatalf("BBB-4 chats = %+v, %v", chats, err)
	}
	left, err := s.ListAgentChats(t.Context(), "AAA", "")
	if err != nil || len(left) != 1 || left[0].ID != plain.ID {
		t.Fatalf("AAA chats = %+v, %v", left, err)
	}
	p, err := s.AgentChatProject(t.Context(), about.ID)
	if err != nil || p.Prefix != "BBB" {
		t.Fatalf("chat project = %+v, %v", p, err)
	}
}
