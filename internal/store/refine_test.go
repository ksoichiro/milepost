package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// manualProject turns auto-apply off so the manual Apply and Dismiss flow
// stays testable.
func manualProject(t *testing.T, s *Store, prefix string) {
	t.Helper()
	mustProject(t, s, prefix)
	if _, err := s.UpdateProject(t.Context(), "tester", prefix, model.UpdateProjectInput{RefineAutoApply: ptr(false)}); err != nil {
		t.Fatal(err)
	}
}

func refineSetup(t *testing.T, s *Store, prefix string) model.DisplayID {
	t.Helper()
	manualProject(t, s, prefix)
	mustTask(t, s, prefix, model.CreateTaskInput{Title: "rough idea", Body: ptr("some body")})
	return mustDisplayID(t, prefix+"-1")
}

func eventCount(t *testing.T, s *Store, typ string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = ?`, typ).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStartRefinementRecordsActivityAndEvent(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	if _, err := s.DB().Exec(`UPDATE projects SET repo_path = '/tmp/repo', refine_language = 'English' WHERE prefix = 'MOD'`); err != nil {
		t.Fatal(err)
	}
	r, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != model.RefinementRunning || r.BaseTitle != "rough idea" || strVal(r.BaseBody) != "some body" || r.Actor != "owner" {
		t.Errorf("refinement = %+v", r)
	}
	if rc.RefinementID != r.ID || rc.DisplayID != "MOD-1" || rc.Title != "rough idea" || rc.Body != "some body" ||
		rc.ProjectName != "MOD project" || rc.RepoPath != "/tmp/repo" || rc.Language != "English" {
		t.Errorf("context = %+v", rc)
	}
	acts := activityRows(t, s, "MOD-1")
	last := acts[len(acts)-1]
	if last.Field != "refine" || strVal(last.NewValue) != "started" || last.Actor != "owner" {
		t.Errorf("activity = %+v", last)
	}
	var payload string
	if err := s.DB().QueryRow(`SELECT payload FROM events WHERE type = 'refinement.started'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if want := `{"display_id":"MOD-1","refinement_id":"` + r.ID + `"}`; payload != want {
		t.Errorf("payload = %s, want %s", payload, want)
	}
}

func TestStartRefinementNullFieldsAreEmpty(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	_, rc, err := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if rc.Body != "" || rc.RepoPath != "" || rc.Language != "" {
		t.Errorf("context = %+v", rc)
	}
}

func TestStartRefinementTwiceConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartRefinement(t.Context(), "owner", id); !errors.Is(err, ErrConflict) {
		t.Fatalf("second start err = %v, want ErrConflict", err)
	}
	if err := s.FailRefinement(t.Context(), r.ID, model.RefineErrorTimeout, "", "Refine failed: timeout"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartRefinement(t.Context(), "owner", id); err != nil {
		t.Errorf("start after fail: %v", err)
	}
}

func TestSucceedRefinementWritesProposalComment(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.SucceedRefinement(t.Context(), r.ID, "Better title", "Better body", nil, "Refine proposal\n\nbody"); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "rough idea" || strVal(d.Body) != "some body" {
		t.Errorf("task changed: %q %q", d.Title, strVal(d.Body))
	}
	if len(d.Comments) != 1 || d.Comments[0].Actor != model.RefineActor || d.Comments[0].Body != "Refine proposal\n\nbody" {
		t.Fatalf("comments = %+v", d.Comments)
	}
	if len(d.Refinements) != 1 {
		t.Fatalf("refinements = %+v", d.Refinements)
	}
	got := d.Refinements[0]
	if got.State != model.RefinementSucceeded || strVal(got.ProposedTitle) != "Better title" || strVal(got.ProposedBody) != "Better body" ||
		strVal(got.CommentID) != d.Comments[0].ID || got.FinishedAt == nil {
		t.Errorf("refinement = %+v", got)
	}
	if eventCount(t, s, "refinement.succeeded") != 1 || eventCount(t, s, "comment.added") != 1 {
		t.Error("missing events")
	}
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", nil, "c"); !errors.Is(err, ErrConflict) {
		t.Errorf("second finish err = %v, want ErrConflict", err)
	}
}

func TestFailRefinementWritesFailureComment(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.FailRefinement(t.Context(), r.ID, model.RefineErrorAuth, "login required", "Refine failed: auth"); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetTask(t.Context(), id)
	if len(d.Comments) != 1 || d.Comments[0].Actor != model.RefineActor || d.Comments[0].Body != "Refine failed: auth" {
		t.Fatalf("comments = %+v", d.Comments)
	}
	got := d.Refinements[0]
	if got.State != model.RefinementFailed || got.ErrorKind == nil || *got.ErrorKind != model.RefineErrorAuth ||
		strVal(got.ErrorDetail) != "login required" || strVal(got.CommentID) != d.Comments[0].ID || got.FinishedAt == nil {
		t.Errorf("refinement = %+v", got)
	}
	if eventCount(t, s, "refinement.failed") != 1 {
		t.Error("missing refinement.failed event")
	}
}

func TestFinishMissingRefinementIsNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.DeleteTask(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", nil, "c"); !errors.Is(err, ErrNotFound) {
		t.Errorf("succeed err = %v, want ErrNotFound", err)
	}
	if err := s.FailRefinement(t.Context(), r.ID, model.RefineErrorOther, "", "c"); !errors.Is(err, ErrNotFound) {
		t.Errorf("fail err = %v, want ErrNotFound", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM comments`).Scan(&n); err != nil || n != 0 {
		t.Errorf("comments = %d, %v", n, err)
	}
}

func TestInterruptRefinements(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c"})
	for _, id := range []string{"MOD-1", "MOD-2"} {
		if _, _, err := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, id)); err != nil {
			t.Fatal(err)
		}
	}
	r3, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-3"))
	if err := s.SucceedRefinement(t.Context(), r3.ID, "t", "b", nil, "proposal"); err != nil {
		t.Fatal(err)
	}
	n, err := s.InterruptRefinements(t.Context(), "Refine failed: interrupted")
	if err != nil || n != 2 {
		t.Fatalf("Interrupt = %d, %v", n, err)
	}
	for _, id := range []string{"MOD-1", "MOD-2"} {
		d, _ := s.GetTask(t.Context(), mustDisplayID(t, id))
		got := d.Refinements[0]
		if got.State != model.RefinementFailed || got.ErrorKind == nil || *got.ErrorKind != model.RefineErrorInterrupted || got.FinishedAt == nil {
			t.Errorf("%s refinement = %+v", id, got)
		}
		if len(d.Comments) != 1 || d.Comments[0].Body != "Refine failed: interrupted" || d.Comments[0].Actor != model.RefineActor {
			t.Errorf("%s comments = %+v", id, d.Comments)
		}
	}
	d3, _ := s.GetTask(t.Context(), mustDisplayID(t, "MOD-3"))
	if d3.Refinements[0].State != model.RefinementSucceeded || len(d3.Comments) != 1 || d3.Comments[0].Body != "proposal" {
		t.Errorf("succeeded row touched: %+v", d3.Refinements[0])
	}
	if n, err := s.InterruptRefinements(t.Context(), "x"); err != nil || n != 0 {
		t.Errorf("second Interrupt = %d, %v", n, err)
	}
}

func TestListRunningRefinements(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, title := range []string{"first", "second", "third"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	r1, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-1"))
	r2, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2"))
	r3, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-3"))
	if err := s.MarkRefinementProcessStarted(t.Context(), r2.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), r3.ID, "t", "b", nil, "c"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListRunningRefinements(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	if list[0].RefinementID != r1.ID || !list[0].Queued || list[0].DisplayID != "MOD-1" || list[0].Title != "first" || list[0].ProjectPrefix != "MOD" {
		t.Errorf("list[0] = %+v", list[0])
	}
	if list[1].RefinementID != r2.ID || list[1].Queued || list[1].Title != "second" {
		t.Errorf("list[1] = %+v", list[1])
	}
	if err := s.MarkRefinementProcessStarted(t.Context(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("mark missing err = %v, want ErrNotFound", err)
	}
}

func TestGetTaskIncludesRefinementsNewestFirst(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Refinements == nil || len(d.Refinements) != 0 {
		t.Fatalf("refinements = %#v, want empty non-nil", d.Refinements)
	}
	r1, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.FailRefinement(t.Context(), r1.ID, model.RefineErrorOther, "", "c"); err != nil {
		t.Fatal(err)
	}
	r2, _, _ := s.StartRefinement(t.Context(), "owner", id)
	d, _ = s.GetTask(t.Context(), id)
	if len(d.Refinements) != 2 || d.Refinements[0].ID != r2.ID || d.Refinements[1].ID != r1.ID {
		t.Errorf("refinements = %+v", d.Refinements)
	}
}

func succeededRefinement(t *testing.T, s *Store, id model.DisplayID) *model.Refinement {
	t.Helper()
	r, _, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), r.ID, "Better title", "Better body", nil, "Refine proposal"); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestApplyRefinementReplacesTitleAndBody(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r := succeededRefinement(t, s, id)
	got, err := s.ApplyRefinement(t.Context(), "alice", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Better title" || strVal(got.Body) != appliedBody("Better body", ptr("some body")) {
		t.Errorf("task = %q %q", got.Title, strVal(got.Body))
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != got.Title || strVal(d.Body) != strVal(got.Body) {
		t.Errorf("stored task = %q %q", d.Title, strVal(d.Body))
	}
	if d.Refinements[0].AppliedAt == nil {
		t.Error("applied_at not set")
	}
	acts := d.Activity
	if len(acts) < 3 {
		t.Fatalf("activity = %+v", acts)
	}
	tail := acts[len(acts)-3:]
	for i, want := range []string{"title", "body", "refine"} {
		if tail[i].Field != want || tail[i].Actor != "alice" {
			t.Errorf("activity[%d] = %+v, want %s by alice", i, tail[i], want)
		}
	}
	if strVal(tail[2].NewValue) != "applied" {
		t.Errorf("refine row = %+v", tail[2])
	}
	if eventCount(t, s, "refinement.applied") != 1 {
		t.Error("missing refinement.applied event")
	}
}

func TestApplyUsesBodyAtApplyTime(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r := succeededRefinement(t, s, id)
	if _, err := s.UpdateTask(t.Context(), "owner", id, model.UpdateTaskInput{Body: ptr("edited"), Priority: ptr("P1")}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ApplyRefinement(t.Context(), "owner", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := appliedBody("Better body", ptr("edited")); strVal(got.Body) != want || !strings.Contains(want, "edited") {
		t.Errorf("body = %q, want %q", strVal(got.Body), want)
	}
	if got.Priority == nil || *got.Priority != "P1" {
		t.Errorf("priority = %v, want P1 kept", got.Priority)
	}
}

func TestAppliedBodyOmitsEmptyOriginal(t *testing.T) {
	t.Parallel()
	if got := appliedBody("new", nil); got != "new" {
		t.Errorf("nil original = %q", got)
	}
	if got := appliedBody("new", ptr("")); got != "new" {
		t.Errorf("empty original = %q", got)
	}
	want := "new\n\n<details>\n<summary>Original text</summary>\n\nold\n\n</details>"
	if got := appliedBody("new", ptr("old")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestApplyRefinementConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	for _, title := range []string{"running", "failed", "applied"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	run, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-1"))
	failed, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2"))
	if err := s.FailRefinement(t.Context(), failed.ID, model.RefineErrorOther, "", "c"); err != nil {
		t.Fatal(err)
	}
	done := succeededRefinement(t, s, mustDisplayID(t, "MOD-3"))
	if _, err := s.ApplyRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-3"), done.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, id, rid string }{
		{"running", "MOD-1", run.ID}, {"failed", "MOD-2", failed.ID}, {"already applied", "MOD-3", done.ID},
	} {
		if _, err := s.ApplyRefinement(t.Context(), "owner", mustDisplayID(t, c.id), c.rid); !errors.Is(err, ErrConflict) {
			t.Errorf("%s: err = %v, want ErrConflict", c.name, err)
		}
	}
}

func TestApplyRefinementWrongTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "other"})
	r := succeededRefinement(t, s, id)
	if _, err := s.ApplyRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2"), r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong task err = %v, want ErrNotFound", err)
	}
	if _, err := s.ApplyRefinement(t.Context(), "owner", id, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing err = %v, want ErrNotFound", err)
	}
}

func TestStartRefinementPassesCommentsWithoutRefineOutput(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	if _, err := s.AddComment(t.Context(), "owner", id, model.CreateCommentInput{Body: "first"}); err != nil {
		t.Fatal(err)
	}
	r, _, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", nil, "Refine proposal\n\nb"); err != nil {
		t.Fatal(err)
	}
	r2, _, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FailRefinement(t.Context(), r2.ID, model.RefineErrorOther, "", "Refine failed: x"); err != nil {
		t.Fatal(err)
	}
	// Other agents write as claude-code too, so their comments must stay.
	if _, err := s.AddComment(t.Context(), model.RefineActor, id, model.CreateCommentInput{Body: "commit abc"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddComment(t.Context(), "owner", id, model.CreateCommentInput{Body: "change of plan"}); err != nil {
		t.Fatal(err)
	}
	_, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range rc.Comments {
		if c.CreatedAt.IsZero() {
			t.Errorf("comment %q has no time", c.Body)
		}
		got = append(got, c.Actor+": "+c.Body)
	}
	want := []string{"owner: first", "claude-code: commit abc", "owner: change of plan"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("comments = %q, want %q", got, want)
	}
}

func TestDismissRefinementMarksDismissed(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r := succeededRefinement(t, s, id)
	before, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.DismissRefinement(t.Context(), "alice", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RefinePending {
		t.Error("returned task still pending")
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Refinements[0].DismissedAt == nil {
		t.Error("dismissed_at not set")
	}
	if d.Title != before.Title || strVal(d.Body) != strVal(before.Body) || !d.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("task changed: %q %q %v, was %q %q %v",
			d.Title, strVal(d.Body), d.UpdatedAt, before.Title, strVal(before.Body), before.UpdatedAt)
	}
	last := d.Activity[len(d.Activity)-1]
	if last.Field != "refine" || strVal(last.NewValue) != "dismissed" || last.Actor != "alice" {
		t.Errorf("last activity = %+v", last)
	}
	if eventCount(t, s, "refinement.dismissed") != 1 {
		t.Error("missing refinement.dismissed event")
	}
}

func TestDismissRefinementConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	for _, title := range []string{"running", "failed", "applied", "dismissed"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	run, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-1"))
	failed, _, _ := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2"))
	if err := s.FailRefinement(t.Context(), failed.ID, model.RefineErrorOther, "", "c"); err != nil {
		t.Fatal(err)
	}
	applied := succeededRefinement(t, s, mustDisplayID(t, "MOD-3"))
	if _, err := s.ApplyRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-3"), applied.ID); err != nil {
		t.Fatal(err)
	}
	dismissed := succeededRefinement(t, s, mustDisplayID(t, "MOD-4"))
	if _, err := s.DismissRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-4"), dismissed.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, id, rid string }{
		{"running", "MOD-1", run.ID}, {"failed", "MOD-2", failed.ID},
		{"already applied", "MOD-3", applied.ID}, {"already dismissed", "MOD-4", dismissed.ID},
	} {
		if _, err := s.DismissRefinement(t.Context(), "owner", mustDisplayID(t, c.id), c.rid); !errors.Is(err, ErrConflict) {
			t.Errorf("%s: err = %v, want ErrConflict", c.name, err)
		}
	}
}

func TestApplyDismissedRefinementConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r := succeededRefinement(t, s, id)
	if _, err := s.DismissRefinement(t.Context(), "owner", id, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyRefinement(t.Context(), "owner", id, r.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("apply after dismiss err = %v, want ErrConflict", err)
	}
}

func TestDismissRefinementWrongTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "other"})
	r := succeededRefinement(t, s, id)
	if _, err := s.DismissRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2"), r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong task err = %v, want ErrNotFound", err)
	}
	if _, err := s.DismissRefinement(t.Context(), "owner", id, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing err = %v, want ErrNotFound", err)
	}
}

func TestRefinePending(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	mustProject(t, s, "AUT")
	ctx := t.Context()
	cases := []struct {
		name  string
		setup func(id model.DisplayID)
		want  bool
	}{
		{"no refinements", func(model.DisplayID) {}, false},
		{"only running", func(id model.DisplayID) {
			if _, _, err := s.StartRefinement(ctx, "owner", id); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"succeeded", func(id model.DisplayID) { succeededRefinement(t, s, id) }, true},
		{"applied and reviewed", func(id model.DisplayID) {
			r := succeededRefinement(t, s, id)
			if _, err := s.ApplyRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReviewRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"dismissed", func(id model.DisplayID) {
			r := succeededRefinement(t, s, id)
			if _, err := s.DismissRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"later run failed", func(id model.DisplayID) {
			succeededRefinement(t, s, id)
			r, _, err := s.StartRefinement(ctx, "owner", id)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.FailRefinement(ctx, r.ID, model.RefineErrorOther, "", "c"); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"superseded by applied", func(id model.DisplayID) {
			succeededRefinement(t, s, id)
			r := succeededRefinement(t, s, id)
			if _, err := s.ApplyRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReviewRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"manually applied, not reviewed", func(id model.DisplayID) {
			r := succeededRefinement(t, s, id)
			if _, err := s.ApplyRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"superseded by open", func(id model.DisplayID) {
			old := succeededRefinement(t, s, id)
			if _, err := s.DismissRefinement(ctx, "owner", id, old.ID); err != nil {
				t.Fatal(err)
			}
			succeededRefinement(t, s, id)
		}, true},
		{"AUT:auto-applied", func(id model.DisplayID) { succeededRefinement(t, s, id) }, true},
		{"AUT:auto-applied and reviewed", func(id model.DisplayID) {
			r := succeededRefinement(t, s, id)
			if _, err := s.ReviewRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"AUT:auto-applied then newer auto-applied reviewed", func(id model.DisplayID) {
			succeededRefinement(t, s, id)
			r := succeededRefinement(t, s, id)
			if _, err := s.ReviewRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"AUT:auto-applied then newer manual dismissed", func(id model.DisplayID) {
			succeededRefinement(t, s, id)
			r, _, err := s.StartRefinement(ctx, "owner", id)
			if err != nil {
				t.Fatal(err)
			}
			obj := &model.Objection{Kind: model.ObjectionResolved, Reason: "x"}
			if err := s.SucceedRefinement(ctx, r.ID, "t", "b", obj, "c"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DismissRefinement(ctx, "owner", id, r.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	want := map[string]bool{}
	for _, c := range cases {
		prefix, name := "MOD", c.name
		if strings.HasPrefix(name, "AUT:") {
			prefix, name = "AUT", strings.TrimPrefix(name, "AUT:")
		}
		task := mustTask(t, s, prefix, model.CreateTaskInput{Title: name})
		c.setup(mustDisplayID(t, task.DisplayID))
		want[task.DisplayID] = c.want
		d, err := s.GetTask(ctx, mustDisplayID(t, task.DisplayID))
		if err != nil {
			t.Fatal(err)
		}
		if d.RefinePending != c.want {
			t.Errorf("%s: detail refine_pending = %v, want %v", c.name, d.RefinePending, c.want)
		}
	}
	page, err := s.ListTasks(ctx, model.ListOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != len(cases) {
		t.Fatalf("listed %d tasks, want %d", len(page.Items), len(cases))
	}
	for _, task := range page.Items {
		if task.RefinePending != want[task.DisplayID] {
			t.Errorf("%s (%s): list refine_pending = %v, want %v", task.DisplayID, task.Title, task.RefinePending, want[task.DisplayID])
		}
	}
}

func TestSucceedRefinementStoresObjection(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	obj := &model.Objection{Kind: model.ObjectionResolved, Reason: "Built in `internal/x.go`."}
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", obj, "c"); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got := d.Refinements[0]
	if got.ObjectionKind == nil || *got.ObjectionKind != model.ObjectionResolved ||
		strVal(got.ObjectionReason) != "Built in `internal/x.go`." {
		t.Errorf("objection = %v %v", got.ObjectionKind, got.ObjectionReason)
	}
}

func TestSucceedRefinementWithoutObjection(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", nil, "c"); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Refinements[0]; got.ObjectionKind != nil || got.ObjectionReason != nil {
		t.Errorf("objection = %v %v, want none", got.ObjectionKind, got.ObjectionReason)
	}
}

func TestStoreStoresObjectionLabel(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	obj := &model.Objection{Kind: model.ObjectionConflict, Reason: "x"}
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", obj, "c"); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := strVal(d.Refinements[0].ObjectionLabel); got != "conflicts with the repository" {
		t.Errorf("label = %q", got)
	}
}

// Rows written before migration 00005 have NULL objection columns.
func TestReadRefinementRowFromBeforeObjectionColumns(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	obj := &model.Objection{Kind: model.ObjectionGone, Reason: "x"}
	if err := s.SucceedRefinement(t.Context(), r.ID, "t", "b", obj, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE refinements SET objection_kind = NULL, objection_reason = NULL WHERE id = ?`, r.ID); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got := d.Refinements[0]
	if got.State != model.RefinementSucceeded || got.ObjectionKind != nil || got.ObjectionReason != nil || got.ObjectionLabel != nil {
		t.Errorf("refinement = %+v, want succeeded with no objection", got)
	}
}

// autoSetup creates an auto-apply project (the default) with one task.
func autoSetup(t *testing.T, s *Store, prefix string, body *string) model.DisplayID {
	t.Helper()
	mustProject(t, s, prefix)
	mustTask(t, s, prefix, model.CreateTaskInput{Title: "rough idea", Body: body})
	return mustDisplayID(t, prefix+"-1")
}

func TestAutoApplyOnSuccess(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoSetup(t, s, "AUT", ptr("some body"))
	succeededRefinement(t, s, id)
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Better title" || strVal(d.Body) != appliedBody("Better body", ptr("some body")) {
		t.Errorf("task = %q %q", d.Title, strVal(d.Body))
	}
	r := d.Refinements[0]
	if r.AppliedAt == nil || !r.AutoApplied || r.ReviewedAt != nil {
		t.Errorf("refinement = applied %v auto %v reviewed %v", r.AppliedAt, r.AutoApplied, r.ReviewedAt)
	}
	tail := d.Activity[len(d.Activity)-3:]
	for i, want := range []string{"title", "body", "refine"} {
		if tail[i].Field != want || tail[i].Actor != model.RefineActor {
			t.Errorf("activity[%d] = %+v, want %s by %s", i, tail[i], want, model.RefineActor)
		}
	}
	if strVal(tail[2].NewValue) != "applied" {
		t.Errorf("refine row = %+v", tail[2])
	}
	if eventCount(t, s, "refinement.succeeded") != 1 || eventCount(t, s, "refinement.applied") != 1 {
		t.Error("want one refinement.succeeded and one refinement.applied event")
	}
	if !d.RefinePending {
		t.Error("auto-applied task not pending review")
	}
	if actor, _ := eventRow(t, s, "task.updated"); actor != model.RefineActor {
		t.Errorf("task.updated actor = %q, want %q", actor, model.RefineActor)
	}
}

func TestAutoApplySkippedWithObjection(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoSetup(t, s, "AUT", ptr("some body"))
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	obj := &model.Objection{Kind: model.ObjectionResolved, Reason: "x"}
	if err := s.SucceedRefinement(t.Context(), r.ID, "Better title", "Better body", obj, "c"); err != nil {
		t.Fatal(err)
	}
	assertNotAutoApplied(t, s, id)
}

func assertNotAutoApplied(t *testing.T, s *Store, id model.DisplayID) {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title == "Better title" || strVal(d.Body) == appliedBody("Better body", ptr("some body")) {
		t.Errorf("task changed: %q %q", d.Title, strVal(d.Body))
	}
	if r := d.Refinements[0]; r.AppliedAt != nil || r.AutoApplied {
		t.Errorf("refinement applied %v auto %v", r.AppliedAt, r.AutoApplied)
	}
	if !d.RefinePending {
		t.Error("not pending")
	}
}

func TestAutoApplySkippedWhenEdited(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]model.UpdateTaskInput{
		"title": {Title: ptr("edited title")},
		"body":  {Body: ptr("edited body")},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			id := autoSetup(t, s, "AUT", ptr("some body"))
			r, _, _ := s.StartRefinement(t.Context(), "owner", id)
			if _, err := s.UpdateTask(t.Context(), "owner", id, in); err != nil {
				t.Fatal(err)
			}
			if err := s.SucceedRefinement(t.Context(), r.ID, "Better title", "Better body", nil, "c"); err != nil {
				t.Fatal(err)
			}
			d, err := s.GetTask(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if d.Title == "Better title" || strings.Contains(strVal(d.Body), "Better body") {
				t.Errorf("task overwritten: %q %q", d.Title, strVal(d.Body))
			}
			if in.Body != nil && strVal(d.Body) != *in.Body {
				t.Errorf("body = %q, want the edited %q", strVal(d.Body), *in.Body)
			}
			if r := d.Refinements[0]; r.AppliedAt != nil || r.AutoApplied || !d.RefinePending {
				t.Errorf("refinement applied %v auto %v pending %v", r.AppliedAt, r.AutoApplied, d.RefinePending)
			}
		})
	}
}

func TestAutoApplySkippedWhenProjectOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	succeededRefinement(t, s, id)
	assertNotAutoApplied(t, s, id)
}

func TestAutoApplyNullBody(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoSetup(t, s, "AUT", nil)
	succeededRefinement(t, s, id)
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if strVal(d.Body) != "Better body" || d.Refinements[0].AppliedAt == nil {
		t.Errorf("body = %q applied %v", strVal(d.Body), d.Refinements[0].AppliedAt)
	}
}

func TestReviewRefinement(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoSetup(t, s, "AUT", ptr("some body"))
	// With refine_review_to_todo on, a backlog task moves; that is covered in
	// refine_review_todo_test.go. Here the review alone must leave it untouched.
	if _, err := s.UpdateProject(t.Context(), "tester", "AUT", model.UpdateProjectInput{RefineReviewToTodo: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	r := succeededRefinement(t, s, id)
	before, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ReviewRefinement(t.Context(), "alice", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RefinePending {
		t.Error("returned task still pending")
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Refinements[0].ReviewedAt == nil || d.RefinePending {
		t.Errorf("reviewed_at %v pending %v", d.Refinements[0].ReviewedAt, d.RefinePending)
	}
	if !d.UpdatedAt.Equal(before.UpdatedAt) || d.Title != before.Title || strVal(d.Body) != strVal(before.Body) {
		t.Error("task changed by review")
	}
	last := d.Activity[len(d.Activity)-1]
	if last.Field != "refine" || strVal(last.NewValue) != "reviewed" || last.Actor != "alice" {
		t.Errorf("last activity = %+v", last)
	}
	if eventCount(t, s, "refinement.reviewed") != 1 {
		t.Error("missing refinement.reviewed event")
	}
}

func TestReviewRefinementConflicts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	id := autoSetup(t, s, "AUT", ptr("some body"))
	r := succeededRefinement(t, s, id)
	if _, err := s.ReviewRefinement(ctx, "alice", id, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewRefinement(ctx, "alice", id, r.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("second review err = %v, want ErrConflict", err)
	}

	mid := refineSetup(t, s, "MOD")
	manual := succeededRefinement(t, s, mid)
	if _, err := s.ReviewRefinement(ctx, "alice", mid, manual.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("unapplied err = %v, want ErrConflict", err)
	}
	if _, err := s.ApplyRefinement(ctx, "alice", mid, manual.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewRefinement(ctx, "alice", mid, manual.ID); err != nil {
		t.Errorf("manually applied err = %v, want nil", err)
	}
	if _, err := s.ReviewRefinement(ctx, "alice", mid, manual.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("second review of manual err = %v, want ErrConflict", err)
	}

	if _, err := s.ReviewRefinement(ctx, "alice", id, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown err = %v, want ErrNotFound", err)
	}
	if _, err := s.ReviewRefinement(ctx, "alice", mid, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other task err = %v, want ErrNotFound", err)
	}
}

// autoStartTask makes a backlog task in an auto start project whose creation
// and edits all happened two hours ago.
func autoStartTask(t *testing.T, s *Store, prefix string) model.DisplayID {
	t.Helper()
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{
		Prefix: prefix, Name: prefix, RepoPath: ptr(t.TempDir()), RefineAutoStart: ptr(true),
	}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, prefix, model.CreateTaskInput{Title: "rough idea"})
	old := formatTime(time.Now().Add(-2 * time.Hour))
	if _, err := s.DB().Exec(`UPDATE tasks SET created_at = ?`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE activity SET at = ?`, old); err != nil {
		t.Fatal(err)
	}
	return mustDisplayID(t, prefix+"-1")
}

func autoStartDue(t *testing.T, s *Store) []model.DisplayID {
	t.Helper()
	ids, err := s.RefineAutoStartCandidates(t.Context(), time.Now().Add(-time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestRefineAutoStartCandidates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoStartTask(t, s, "AAA")
	if got := autoStartDue(t, s); len(got) != 1 || got[0] != id {
		t.Fatalf("candidates = %v, want [%v]", got, id)
	}

	exclusions := []struct {
		name  string
		setup string
	}{
		{"flag off", `UPDATE projects SET refine_auto_start = 0`},
		{"no repo_path", `UPDATE projects SET repo_path = NULL`},
		{"empty repo_path", `UPDATE projects SET repo_path = ''`},
		{"archived project", `UPDATE projects SET archived_at = '2026-01-01T00:00:00.000000000Z'`},
		{"todo status", `UPDATE tasks SET status_id = (SELECT id FROM statuses WHERE category = 'todo' LIMIT 1)`},
	}
	for _, tc := range exclusions {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			autoStartTask(t, s, "AAA")
			if _, err := s.DB().Exec(tc.setup); err != nil {
				t.Fatal(err)
			}
			if got := autoStartDue(t, s); len(got) != 0 {
				t.Fatalf("candidates = %v, want none", got)
			}
		})
	}
	for _, state := range []string{"running", "failed", "interrupted", "succeeded", "applied", "dismissed"} {
		t.Run("refinement "+state, func(t *testing.T) {
			s := newTestStore(t)
			autoStartTask(t, s, "AAA")
			now := nowString()
			if _, err := s.DB().Exec(
				`INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at)
				 SELECT 'r1', id, ?, 'owner', title, ?, ?, ? FROM tasks`, state, now, now, now); err != nil {
				t.Fatal(err)
			}
			if got := autoStartDue(t, s); len(got) != 0 {
				t.Fatalf("candidates = %v, want none", got)
			}
		})
	}
}

func TestRefineAutoStartWaitRestartsOnTitleOrBodyEdit(t *testing.T) {
	t.Parallel()
	for _, in := range []model.UpdateTaskInput{{Title: ptr("sharper idea")}, {Body: ptr("details")}} {
		s := newTestStore(t)
		id := autoStartTask(t, s, "AAA")
		if _, err := s.UpdateTask(t.Context(), "tester", id, in); err != nil {
			t.Fatal(err)
		}
		if got := autoStartDue(t, s); len(got) != 0 {
			t.Fatalf("after %+v candidates = %v, want none", in, got)
		}
		// Once the wait has passed since that edit the task is due again.
		later, err := s.RefineAutoStartCandidates(t.Context(), time.Now().Add(time.Minute), 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(later) != 1 {
			t.Fatalf("after the wait candidates = %v, want 1", later)
		}
	}
}

func TestRefineAutoStartWaitIgnoresOtherUpdates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoStartTask(t, s, "AAA")
	if _, err := s.AddComment(t.Context(), "tester", id, model.CreateCommentInput{Body: "note"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(t.Context(), "tester", id, model.UpdateTaskInput{Priority: ptr("P1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(t.Context(), "tester", id, model.UpdateTaskInput{Status: ptr("Todo")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(t.Context(), "tester", id, model.UpdateTaskInput{Status: ptr("Backlog")}); err != nil {
		t.Fatal(err)
	}
	if got := autoStartDue(t, s); len(got) != 1 {
		t.Fatalf("candidates = %v, want the task still due", got)
	}
}

func TestRefineAutoStartCandidatesHonoursLimitOldestFirst(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	autoStartTask(t, s, "AAA")
	for i := 0; i < 2; i++ {
		mustTask(t, s, "AAA", model.CreateTaskInput{Title: "later idea"})
	}
	// Task 1 stays two hours old, task 2 is one and a half, task 3 one hour and
	// ten minutes, all before the cut off.
	for n, age := range map[int]time.Duration{2: 90 * time.Minute, 3: 70 * time.Minute} {
		at := formatTime(time.Now().Add(-age))
		if _, err := s.DB().Exec(`UPDATE tasks SET created_at = ? WHERE number = ?`, at, n); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB().Exec(`UPDATE activity SET at = ? WHERE task_id = (SELECT id FROM tasks WHERE number = ?)`, at, n); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.RefineAutoStartCandidates(t.Context(), time.Now().Add(-time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Number != 1 || got[1].Number != 2 {
		t.Fatalf("candidates = %v, want AAA-1 then AAA-2", got)
	}
}

func TestStartRefinementCarriesRelatedTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "linked work", Parent: ptr("MOD-1")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "peer"})
	if err := s.LinkTasks(t.Context(), "tester", id, mustDisplayID(t, "MOD-3"), "related"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkPullRequest(t.Context(), "tester", mustDisplayID(t, "MOD-3"),
		model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE pull_requests SET state = 'OPEN', is_draft = 1`); err != nil {
		t.Fatal(err)
	}
	_, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.RefineRelated{}
	for _, r := range rc.Related {
		got[r.DisplayID] = r
	}
	if len(got) != 2 || got["MOD-2"].Link != "child" || got["MOD-3"].Link != "related" {
		t.Fatalf("related = %+v", rc.Related)
	}
	peer := got["MOD-3"]
	if peer.Title != "peer" || peer.Status == "" || len(peer.PullRequests) != 1 ||
		peer.PullRequests[0].URL != "https://github.com/o/r/pull/7" || peer.PullRequests[0].State != "draft" {
		t.Errorf("peer = %+v", peer)
	}
}

func TestStartRefinementRelatedIsCapped(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	for i := range model.RefineMaxRelated + 3 {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "child " + strings.Repeat("x", i), Parent: ptr("MOD-1")})
	}
	_, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(rc.Related) != model.RefineMaxRelated {
		t.Errorf("related = %d, want %d", len(rc.Related), model.RefineMaxRelated)
	}
}

func recordRefineFinished(s *Store) *[]model.RefineFinished {
	var got []model.RefineFinished
	s.SetRefineNotifier(func(f model.RefineFinished) { got = append(got, f) })
	return &got
}

func TestRefineNotifierOutcomes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	got := recordRefineFinished(s)

	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if len(*got) != 0 {
		t.Fatalf("start notified: %+v", *got)
	}
	if err := s.SucceedRefinement(t.Context(), r.ID, "Better", "body", nil, "c"); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 || (*got)[0] != (model.RefineFinished{
		RefinementID: r.ID, DisplayID: "MOD-1", ProjectPrefix: "MOD", Title: "rough idea", Outcome: model.RefineRefined,
	}) {
		t.Fatalf("succeed notified %+v", *got)
	}
	// A second finish conflicts and must not notify.
	_ = s.SucceedRefinement(t.Context(), r.ID, "t", "b", nil, "c")
	if len(*got) != 1 {
		t.Errorf("conflicting finish notified: %+v", *got)
	}

	r2, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.FailRefinement(t.Context(), r2.ID, model.RefineErrorInterrupted, "", "c"); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 || (*got)[1].Outcome != model.RefineFailed || (*got)[1].RefinementID != r2.ID {
		t.Errorf("fail notified %+v", *got)
	}
}

func TestRefineNotifierAutoApplied(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoSetup(t, s, "AUT", ptr("some body"))
	got := recordRefineFinished(s)
	succeededRefinement(t, s, id)
	// The title is the one after the auto-apply.
	if len(*got) != 1 || (*got)[0].Outcome != model.RefineApplied || (*got)[0].Title != "Better title" {
		t.Errorf("notified %+v", *got)
	}
}

func TestRefineNotifierInterrupted(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	for _, id := range []string{"MOD-1", "MOD-2"} {
		if _, _, err := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, id)); err != nil {
			t.Fatal(err)
		}
	}
	got := recordRefineFinished(s)
	if n, err := s.InterruptRefinements(t.Context(), "x"); err != nil || n != 2 {
		t.Fatalf("Interrupt = %d, %v", n, err)
	}
	if len(*got) != 2 || (*got)[0].Outcome != model.RefineFailed || (*got)[1].Outcome != model.RefineFailed ||
		(*got)[0].DisplayID != "MOD-1" || (*got)[1].DisplayID != "MOD-2" {
		t.Errorf("notified %+v", *got)
	}
}

func TestRefineFailed(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	manualProject(t, s, "MOD")
	ctx := t.Context()
	fail := func(id model.DisplayID) {
		r, _, err := s.StartRefinement(ctx, "owner", id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.FailRefinement(ctx, r.ID, model.RefineErrorOther, "", "c"); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name  string
		setup func(id model.DisplayID)
		want  bool
	}{
		{"no refinements", func(model.DisplayID) {}, false},
		{"failed", fail, true},
		// A newer run supersedes the failure, so the mark goes as soon as the
		// next operation starts.
		{"retry running", func(id model.DisplayID) {
			fail(id)
			if _, _, err := s.StartRefinement(ctx, "owner", id); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"retry succeeded", func(id model.DisplayID) {
			fail(id)
			succeededRefinement(t, s, id)
		}, false},
		{"failed after succeeded", func(id model.DisplayID) {
			succeededRefinement(t, s, id)
			fail(id)
		}, true},
		// The owner stopped the run, which is no failure to point out.
		{"stopped", func(id model.DisplayID) {
			r, _, err := s.StartRefinement(ctx, "owner", id)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.FailRefinement(ctx, r.ID, model.RefineErrorCancelled, "", "c"); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, c := range cases {
		task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: c.name})
		id := mustDisplayID(t, task.DisplayID)
		c.setup(id)
		d, err := s.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if d.RefineFailed != c.want {
			t.Errorf("%s: refine_failed = %v, want %v", c.name, d.RefineFailed, c.want)
		}
	}
}

// A long history must not make every task response carry every old proposal.
// Only the proposal still waiting for a decision keeps its bodies.
func TestGetTaskOmitsBodiesOfDecidedRefinements(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	finish := func(title string) *model.Refinement {
		t.Helper()
		r, _, err := s.StartRefinement(t.Context(), "owner", id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SucceedRefinement(t.Context(), r.ID, title, title+" body", nil, "proposal"); err != nil {
			t.Fatal(err)
		}
		return r
	}
	dismissed := finish("dismissed")
	if _, err := s.DismissRefinement(t.Context(), "owner", id, dismissed.ID); err != nil {
		t.Fatal(err)
	}
	superseded := finish("superseded")
	pending := finish("pending")

	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Refinements) != 3 {
		t.Fatalf("refinements = %d, want all 3", len(d.Refinements))
	}
	for _, got := range d.Refinements {
		switch got.ID {
		case pending.ID:
			if strVal(got.BaseBody) != "some body" || strVal(got.ProposedBody) != "pending body" {
				t.Errorf("pending lost its bodies: base %q proposed %q", strVal(got.BaseBody), strVal(got.ProposedBody))
			}
		case dismissed.ID, superseded.ID:
			if got.BaseBody != nil || got.ProposedBody != nil {
				t.Errorf("%s kept bodies: base %q proposed %q", got.ID, strVal(got.BaseBody), strVal(got.ProposedBody))
			}
			// The rest of the history stays, since the activity feed links to it.
			if strVal(got.ProposedTitle) == "" || got.CommentID == nil {
				t.Errorf("%s lost its title or comment link: %+v", got.ID, got)
			}
		}
	}
}

func TestStartRefinementCarriesInstructions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	if _, err := s.DB().Exec(`UPDATE projects SET refine_instructions = 'Do not ask about naming.' WHERE prefix = 'MOD'`); err != nil {
		t.Fatal(err)
	}
	_, rc, err := s.StartRefinement(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Instructions != "Do not ask about naming." {
		t.Errorf("Instructions = %q", rc.Instructions)
	}
}

func TestApplyCreatesProposedLabelOnce(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "second", Body: ptr("b")})
	id2 := mustDisplayID(t, "MOD-2")

	if got, _ := s.ListLabelSummaries(t.Context(), "MOD"); len(got) != 0 {
		t.Fatalf("labels before apply = %v, want none", got)
	}
	for _, tid := range []model.DisplayID{id, id2} {
		r, _, _ := s.StartRefinement(t.Context(), "owner", tid)
		if err := s.SucceedRefinementLabeled(t.Context(), r.ID, "t", "b", "Bug", nil, "c"); err != nil {
			t.Fatal(err)
		}
		d, _ := s.GetTask(t.Context(), tid)
		if got := strVal(d.Refinements[0].ProposedLabel); got != "bug" {
			t.Fatalf("proposed label = %q, want bug", got)
		}
		if len(d.Labels) != 0 {
			t.Fatalf("labels before apply on %s = %v", tid, labelNamesOf(&d.Task))
		}
		out, err := s.ApplyRefinement(t.Context(), "owner", tid, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := labelNamesOf(out); len(got) != 1 || got[0] != "bug" {
			t.Errorf("labels after apply = %v, want [bug]", got)
		}
	}
	got, _ := s.ListLabelSummaries(t.Context(), "MOD")
	if len(got) != 1 || got[0].Name != "bug" || got[0].Color != "#d73a4a" {
		t.Errorf("project labels = %+v, want one bug label", got)
	}
}

func TestApplyKeepsExistingLabelsAndReusesSameName(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	for _, n := range []string{"BUG", "area:web", "feat"} {
		if _, err := s.CreateLabel(t.Context(), "owner", "MOD", model.CreateLabelInput{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.UpdateTask(t.Context(), "owner", id, model.UpdateTaskInput{Labels: &[]string{"area:web", "feat"}}); err != nil {
		t.Fatal(err)
	}
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.SucceedRefinementLabeled(t.Context(), r.ID, "t", "b", "bug", nil, "c"); err != nil {
		t.Fatal(err)
	}
	out, err := s.ApplyRefinement(t.Context(), "owner", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The hand-set kind label stays and the existing BUG label is reused.
	if got := labelNamesOf(out); len(got) != 3 || got[0] != "area:web" || got[1] != "BUG" || got[2] != "feat" {
		t.Errorf("labels = %v, want [area:web BUG feat]", got)
	}
	if got, _ := s.ListLabelSummaries(t.Context(), "MOD"); len(got) != 3 {
		t.Errorf("project has %d labels, want 3", len(got))
	}
}

func TestSucceedRefinementIgnoresLabelOutsideSet(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := refineSetup(t, s, "MOD")
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.SucceedRefinementLabeled(t.Context(), r.ID, "t", "b", "enhancement", nil, "c"); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetTask(t.Context(), id)
	if d.Refinements[0].ProposedLabel != nil {
		t.Errorf("proposed label = %v, want none", *d.Refinements[0].ProposedLabel)
	}
	out, err := s.ApplyRefinement(t.Context(), "owner", id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Labels) != 0 {
		t.Errorf("labels = %v, want none", labelNamesOf(out))
	}
}

func TestAutoApplyAddsProposedLabel(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoSetup(t, s, "AUT", ptr("some body"))
	r, _, _ := s.StartRefinement(t.Context(), "owner", id)
	if err := s.SucceedRefinementLabeled(t.Context(), r.ID, "Better", "b", "perf", nil, "c"); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetTask(t.Context(), id)
	if got := labelNamesOf(&d.Task); len(got) != 1 || got[0] != "perf" {
		t.Errorf("labels = %v, want [perf]", got)
	}
}
