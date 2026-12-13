package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// sortSetup makes the inbox IN with one task and two target projects, AAA
// (one open task) and BBB, plus an archived ZZZ that a sort may never pick.
func sortSetup(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	mustProject(t, s, "IN")
	if _, err := setInbox(t, s, "IN", true); err != nil {
		t.Fatal(err)
	}
	body := "see https://example.com/thread"
	mustTask(t, s, "IN", model.CreateTaskInput{Title: "answer the thread", Body: &body})
	seedTasks(t, s, "AAA", 1)
	seedTasks(t, s, "BBB", 0)
	mustProject(t, s, "ZZZ")
	archived := true
	if _, err := s.UpdateProject(t.Context(), "tester", "ZZZ", model.UpdateProjectInput{Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	return s
}

func mustStartSort(t *testing.T, s *Store, id string) *model.InboxSort {
	t.Helper()
	x, err := s.CreateInboxSort(t.Context(), "owner", mustDisplayID(t, id), "claude")
	if err != nil {
		t.Fatalf("CreateInboxSort(%s): %v", id, err)
	}
	return x
}

func mustFinishSort(t *testing.T, s *Store, id string, res model.SortResult) *model.InboxSort {
	t.Helper()
	x, err := s.FinishInboxSort(t.Context(), id, res)
	if err != nil {
		t.Fatalf("FinishInboxSort: %v", err)
	}
	return x
}

func lastComment(t *testing.T, s *Store, id string) string {
	t.Helper()
	d, err := s.GetTask(t.Context(), mustDisplayID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) == 0 {
		return ""
	}
	return d.Comments[len(d.Comments)-1].Body
}

func TestCreateInboxSortRules(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	if _, err := s.CreateInboxSort(t.Context(), "owner", mustDisplayID(t, "AAA-1"), "claude"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("sort outside the inbox err = %v, want ErrInvalid", err)
	}
	mustStartSort(t, s, "IN-1")
	if _, err := s.CreateInboxSort(t.Context(), "owner", mustDisplayID(t, "IN-1"), "claude"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second running sort err = %v, want ErrConflict", err)
	}
}

func TestFinishInboxSortMovesAndRewrites(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	got := mustFinishSort(t, s, x.ID, model.SortResult{
		ReadState: model.SortReadDone, Decision: model.SortMove, Project: "aaa", Reason: "about AAA",
		Title: "Reply to the design thread", Body: "Alice asks for a reply by Friday.\n\nSource: https://example.com/thread",
	})
	if got.State != model.ScanSucceeded || got.Outcome != model.SortMoved || got.MovedTo != "AAA-2" || !got.Rewritten {
		t.Fatalf("sort = %+v, want succeeded, moved to AAA-2, rewritten", got)
	}
	task, err := s.GetTask(t.Context(), mustDisplayID(t, "IN-1"))
	if err != nil {
		t.Fatal(err)
	}
	if task.DisplayID != "AAA-2" || task.Title != "Reply to the design thread" {
		t.Fatalf("task = %s %q, want AAA-2 with the new title", task.DisplayID, task.Title)
	}
	if b := derefStr(task.Body); !strings.HasPrefix(b, "Alice asks") || !strings.Contains(b, "<summary>Original text</summary>\n\nsee https://example.com/thread") {
		t.Fatalf("body = %q, want the rewrite with the original folded", b)
	}
	if c := lastComment(t, s, "AAA-2"); !strings.HasPrefix(c, model.SortCommentPrefix+"moved to AAA as AAA-2.") || !strings.Contains(c, "about AAA") {
		t.Fatalf("comment = %q", c)
	}
	list, err := s.ListInboxSorts(t.Context(), "IN")
	if err != nil || len(list) != 0 {
		t.Fatalf("inbox sorts after the move = %+v, %v; want none", list, err)
	}
	if latest, err := s.LatestInboxSort(t.Context(), mustDisplayID(t, "AAA-2")); err != nil || latest == nil || latest.ID != x.ID {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
}

func TestFinishInboxSortStaysWithCandidates(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	got := mustFinishSort(t, s, x.ID, model.SortResult{
		ReadState: model.SortReadUnavailable, Decision: model.SortStay, Reason: "unclear",
		Candidates: []model.SortCandidate{{Project: "bbb", Reason: "maybe B"}, {Project: "ZZZ", Reason: "archived"},
			{Project: "IN", Reason: "inbox"}, {Project: "NOPE", Reason: "unknown"}, {Project: "BBB", Reason: "repeat"}, {Project: "AAA", Reason: "maybe A"}},
		Title: "Answer the thread", Body: "Rewritten.",
	})
	if got.Outcome != model.SortStayed || got.Decision != model.SortStay {
		t.Fatalf("sort = %+v, want stayed", got)
	}
	if len(got.Candidates) != 2 || got.Candidates[0].Project != "BBB" || got.Candidates[1].Project != "AAA" {
		t.Fatalf("candidates = %+v, want BBB then AAA only", got.Candidates)
	}
	c := lastComment(t, s, "IN-1")
	for _, want := range []string{"stays in the inbox", "- BBB: maybe B", "no read tools are set"} {
		if !strings.Contains(c, want) {
			t.Errorf("comment %q lacks %q", c, want)
		}
	}
	list, err := s.ListInboxSorts(t.Context(), "IN")
	if err != nil || len(list) != 1 || list[0].ID != x.ID {
		t.Fatalf("inbox sorts = %+v, %v", list, err)
	}
}

func TestFinishInboxSortUnknownProjectStays(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	for _, project := range []string{"ZZZ", "IN", "NOPE", ""} {
		task := mustTask(t, s, "IN", model.CreateTaskInput{Title: "x " + project})
		x := mustStartSort(t, s, task.DisplayID)
		got := mustFinishSort(t, s, x.ID, model.SortResult{Decision: model.SortMove, Project: project, Reason: "r", Title: "t", Body: "b"})
		if got.Decision != model.SortStay || got.Project != "" || got.Outcome != model.SortStayed {
			t.Errorf("move to %q = %+v, want a stay", project, got)
		}
		if c := lastComment(t, s, task.DisplayID); !strings.Contains(c, "No project fitted") {
			t.Errorf("move to %q comment = %q", project, c)
		}
	}
}

func TestFinishInboxSortKeepsOwnerEdits(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	title := "owner title"
	high := "P1"
	if _, err := s.UpdateTask(t.Context(), "owner", mustDisplayID(t, "IN-1"), model.UpdateTaskInput{Title: &title, Priority: &high}); err != nil {
		t.Fatal(err)
	}
	got := mustFinishSort(t, s, x.ID, model.SortResult{Decision: model.SortMove, Project: "BBB", Reason: "B", Title: "AI title", Body: "AI body"})
	if got.Rewritten || got.Outcome != model.SortMoved {
		t.Fatalf("sort = %+v, want moved without the rewrite", got)
	}
	task, err := s.GetTask(t.Context(), mustDisplayID(t, "BBB-1"))
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "owner title" || task.Priority == nil || *task.Priority != "P1" {
		t.Fatalf("task = %q %v, want the owner's title and priority", task.Title, task.Priority)
	}
	if c := lastComment(t, s, "BBB-1"); !strings.Contains(c, "**Title:** AI title\n\nAI body") {
		t.Fatalf("comment = %q, want the rewrite kept in the comment", c)
	}
}

func TestFinishInboxSortAutoMoveOff(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	off := false
	p, err := s.UpdateProject(t.Context(), "tester", "IN", model.UpdateProjectInput{InboxAutoMove: &off})
	if err != nil || p.InboxAutoMove {
		t.Fatalf("set inbox_auto_move = %+v, %v", p, err)
	}
	x := mustStartSort(t, s, "IN-1")
	got := mustFinishSort(t, s, x.ID, model.SortResult{Decision: model.SortMove, Project: "AAA", Reason: "A",
		Candidates: []model.SortCandidate{{Project: "BBB", Reason: "B"}}, Title: "t", Body: "b"})
	if got.Outcome != model.SortStayed || len(got.Candidates) != 2 || got.Candidates[0] != (model.SortCandidate{Project: "AAA", Reason: "A"}) {
		t.Fatalf("sort = %+v, want stayed with AAA offered first", got)
	}
	if c := lastComment(t, s, "IN-1"); !strings.Contains(c, "Move automatically is off") {
		t.Fatalf("comment = %q", c)
	}
}

func TestFinishInboxSortRefusedMove(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	// A recorded branch ties the task to its project's repository.
	if _, err := s.RecordBranch(t.Context(), "tester", mustDisplayID(t, "IN-1"), model.RecordBranchInput{Branch: "topic"}); err != nil {
		t.Fatal(err)
	}
	x := mustStartSort(t, s, "IN-1")
	got := mustFinishSort(t, s, x.ID, model.SortResult{Decision: model.SortMove, Project: "AAA", Reason: "A", Title: "t", Body: "b"})
	if got.Outcome != model.SortRefused || got.MovedTo != "" || len(got.Candidates) != 1 {
		t.Fatalf("sort = %+v, want refused with AAA offered", got)
	}
	if c := lastComment(t, s, "IN-1"); !strings.Contains(c, "the move was refused: IN-1 has recorded branches") {
		t.Fatalf("comment = %q", c)
	}
}

func TestFinishInboxSortAfterOwnerMovedTheTask(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	if _, err := s.MoveTaskToProject(t.Context(), "owner", mustDisplayID(t, "IN-1"), model.MoveTaskToProjectInput{Project: "BBB"}); err != nil {
		t.Fatalf("a running sort must not block a manual move: %v", err)
	}
	got := mustFinishSort(t, s, x.ID, model.SortResult{Decision: model.SortMove, Project: "AAA", Reason: "A", Title: "t", Body: "b"})
	if got.Outcome != model.SortDiscarded || got.CommentID != nil {
		t.Fatalf("sort = %+v, want discarded without a comment", got)
	}
	task, err := s.GetTask(t.Context(), mustDisplayID(t, "IN-1"))
	if err != nil || task.DisplayID != "BBB-1" || task.Title != "answer the thread" {
		t.Fatalf("task = %+v, %v; want it untouched in BBB", task, err)
	}
	if _, err := s.FinishInboxSort(t.Context(), x.ID, model.SortResult{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second finish err = %v, want ErrConflict", err)
	}
}

func TestInboxSortInput(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	first := mustStartSort(t, s, "IN-1")
	mustFinishSort(t, s, first.ID, model.SortResult{Decision: model.SortStay, Reason: "r", Title: "t", Body: "b"})
	if _, err := s.AddComment(t.Context(), "owner", mustDisplayID(t, "IN-1"), model.CreateCommentInput{Body: "it is about AAA"}); err != nil {
		t.Fatal(err)
	}
	x := mustStartSort(t, s, "IN-1")
	in, err := s.InboxSortInput(t.Context(), x.ID)
	if err != nil {
		t.Fatal(err)
	}
	if in.Task.DisplayID != "IN-1" || len(in.Task.Comments) != 1 || in.Task.Comments[0].Body != "it is about AAA" {
		t.Fatalf("task = %+v, want only the owner's comment", in.Task)
	}
	if len(in.Projects) != 2 || in.Projects[0].Prefix != "AAA" || in.Projects[1].Prefix != "BBB" {
		t.Fatalf("projects = %+v, want AAA and BBB", in.Projects)
	}
	if len(in.Projects[0].Titles) != 1 {
		t.Fatalf("AAA titles = %v, want its open task", in.Projects[0].Titles)
	}
}

func TestFailAndInterruptInboxSorts(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	if err := s.FailInboxSort(t.Context(), x.ID, model.RefineErrorTimeout, "slow"); err != nil {
		t.Fatal(err)
	}
	if err := s.FailInboxSort(t.Context(), x.ID, model.RefineErrorTimeout, "slow"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second fail err = %v, want ErrConflict", err)
	}
	latest, err := s.LatestInboxSort(t.Context(), mustDisplayID(t, "IN-1"))
	if err != nil || latest.State != model.ScanFailed || latest.ErrorKind != string(model.RefineErrorTimeout) {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	mustStartSort(t, s, "IN-1")
	if n, err := s.InterruptInboxSorts(t.Context()); err != nil || n != 1 {
		t.Fatalf("interrupt = %d, %v", n, err)
	}
	mustStartSort(t, s, "IN-1")
}
