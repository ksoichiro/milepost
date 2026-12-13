package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// reviewGit lists the merges in res and confirms the SHAs in merges, keyed by
// any accepted spelling, as merge commits of main.
type reviewGit struct {
	mergedGit
	merges map[string]string
	repo   string
	// day is what CommitDate answers.
	day time.Time
}

func (f *reviewGit) CommitDate(_ context.Context, _, _ string) (time.Time, error) {
	return f.day, nil
}

func (f *reviewGit) MainMerge(_ context.Context, repo, rev string) (string, error) {
	f.repo = repo
	return f.merges[rev], nil
}

const (
	reviewSHA  = "1111111111111111111111111111111111111111"
	reviewSHA2 = "2222222222222222222222222222222222222222"
)

func newReviewStore(t *testing.T) (*Store, *reviewGit, string) {
	t.Helper()
	s := newTestStore(t)
	fake := &reviewGit{
		mergedGit: mergedGit{res: gitstate.MergedResult{Commits: []gitstate.MergedCommit{
			{SHA: reviewSHA, Subject: "Merge branch 'a'"},
			{SHA: reviewSHA2, Subject: "Merge branch 'b'"},
		}}},
		merges: map[string]string{reviewSHA: reviewSHA, reviewSHA[:7]: reviewSHA, reviewSHA2: reviewSHA2},
	}
	s.SetGitState(fake)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	return s, fake, repo
}

func TestPutMergedReview(t *testing.T) {
	t.Parallel()
	s, fake, repo := newReviewStore(t)
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})

	got, err := s.PutMergedReview(t.Context(), "owner", "MOD", reviewSHA[:7], model.PutMergedReviewInput{Verdict: "problem", Note: "broke it"})
	if err != nil {
		t.Fatal(err)
	}
	if fake.repo != repo {
		t.Errorf("checked repo %q, want %q", fake.repo, repo)
	}
	if got.Verdict != "problem" || got.Note != "broke it" || got.Actor != "owner" || got.CreatedAt.IsZero() || !got.UpdatedAt.Equal(got.CreatedAt) {
		t.Fatalf("review = %+v", got)
	}
	// The abbreviated SHA is stored as the full one.
	if n := countRows(t, s, `SELECT COUNT(*) FROM merge_reviews WHERE merge_commit = ?`, reviewSHA); n != 1 {
		t.Fatalf("rows = %d", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'merge_review.set'`); n != 1 {
		t.Fatalf("events = %d", n)
	}

	// A second PUT replaces the verdict, note and actor and keeps created_at.
	again, err := s.PutMergedReview(t.Context(), "agent", "MOD", reviewSHA, model.PutMergedReviewInput{Verdict: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Verdict != "ok" || again.Note != "" || again.Actor != "agent" || !again.CreatedAt.Equal(got.CreatedAt) || again.UpdatedAt.Before(got.UpdatedAt) {
		t.Fatalf("again = %+v, first %+v", again, got)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM merge_reviews`); n != 1 {
		t.Fatalf("rows = %d", n)
	}

	// A mark never touches a task.
	after, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if after.StatusID != task.StatusID || !after.UpdatedAt.Equal(task.UpdatedAt) {
		t.Fatalf("task changed: %+v -> %+v", task, after)
	}
}

func TestPutMergedReviewRejects(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	ctx := t.Context()
	if _, err := s.PutMergedReview(ctx, "me", "MOD", "3333333333333333333333333333333333333333", model.PutMergedReviewInput{Verdict: "ok"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not a merge: err = %v", err)
	}
	if _, err := s.PutMergedReview(ctx, "me", "NOPE", reviewSHA, model.PutMergedReviewInput{Verdict: "ok"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: err = %v", err)
	}
	if _, err := s.PutMergedReview(ctx, "me", "MOD", reviewSHA, model.PutMergedReviewInput{Verdict: "maybe"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad verdict: err = %v", err)
	}
	// A git without the check cannot confirm anything.
	s.SetGitState(&fakeGit{})
	if _, err := s.PutMergedReview(ctx, "me", "MOD", reviewSHA, model.PutMergedReviewInput{Verdict: "ok"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no checker: err = %v", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM merge_reviews`); n != 0 {
		t.Fatalf("rows = %d", n)
	}
}

func TestDeleteMergedReview(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	ctx := t.Context()
	if _, err := s.PutMergedReview(ctx, "me", "MOD", reviewSHA, model.PutMergedReviewInput{Verdict: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMergedReview(ctx, "me", "MOD", reviewSHA[:7]); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM merge_reviews`); n != 0 {
		t.Fatalf("rows = %d", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'merge_review.removed'`); n != 1 {
		t.Fatalf("events = %d", n)
	}
	// Removing a mark that is not there is not an error and writes no event.
	if err := s.DeleteMergedReview(ctx, "me", "MOD", reviewSHA); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'merge_review.removed'`); n != 1 {
		t.Fatalf("events = %d", n)
	}
	if err := s.DeleteMergedReview(ctx, "me", "MOD", "3333333333333333333333333333333333333333"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not a merge: err = %v", err)
	}
	if err := s.DeleteMergedReview(ctx, "me", "NOPE", reviewSHA); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: err = %v", err)
	}
}

func TestProjectMergedCarriesReviews(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	ctx := t.Context()
	if _, err := s.PutMergedReview(ctx, "owner", "MOD", reviewSHA2, model.PutMergedReviewInput{Verdict: "problem", Note: "n"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ProjectMerged(ctx, "MOD", "2026-11-22", "2026-11-22", "")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]model.MergedItem{}
	for _, it := range got.Items {
		by[it.SHA] = it
	}
	if by[reviewSHA].Review != nil {
		t.Fatalf("unmarked item has %+v", by[reviewSHA].Review)
	}
	r := by[reviewSHA2].Review
	if r == nil || r.Verdict != "problem" || r.Note != "n" || r.Actor != "owner" {
		t.Fatalf("review = %+v", r)
	}
}

func TestGetTaskBranchCarriesReview(t *testing.T) {
	t.Parallel()
	s, fake, _ := newReviewStore(t)
	ctx := t.Context()
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.RecordBranch(ctx, "me", id, model.RecordBranchInput{Branch: "feat/x"}); err != nil {
		t.Fatal(err)
	}
	fake.fakeGit.res = model.BranchMerge{Stage: model.BranchStageMerged, MergeCommit: reviewSHA, Known: true}

	d, err := s.GetTask(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Branches[0].Merge.Review; r != nil {
		t.Fatalf("unmarked merge has %+v", r)
	}
	if _, err := s.PutMergedReview(ctx, "owner", "MOD", reviewSHA, model.PutMergedReviewInput{Verdict: "problem", Note: "n"}); err != nil {
		t.Fatal(err)
	}
	if d, err = s.GetTask(ctx, id); err != nil {
		t.Fatal(err)
	}
	if r := d.Branches[0].Merge.Review; r == nil || r.Verdict != "problem" || r.Note != "n" {
		t.Fatalf("review = %+v", r)
	}
}

func TestProjectMergedSHAPicksDay(t *testing.T) {
	t.Parallel()
	s, fake, _ := newReviewStore(t)
	fake.day = time.Date(2026, 11, 20, 15, 0, 0, 0, time.Local)
	ctx := t.Context()

	got, err := s.ProjectMerged(ctx, "MOD", "", "", reviewSHA[:7])
	if err != nil {
		t.Fatal(err)
	}
	if got.From != "2026-11-20" || got.To != "2026-11-20" {
		t.Fatalf("range = %s..%s", got.From, got.To)
	}
	// An explicit range wins over the SHA.
	got, err = s.ProjectMerged(ctx, "MOD", "2026-11-22", "2026-11-22", reviewSHA)
	if err != nil || got.From != "2026-11-22" {
		t.Fatalf("explicit range: %v, %+v", err, got)
	}
	// A SHA that is not a merge of main falls back to the default range.
	got, err = s.ProjectMerged(ctx, "MOD", "", "", "3333333333333333333333333333333333333333")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(time.Local)
	wantFrom := now.AddDate(0, 0, -(UnreviewedMergedDays - 1)).Format("2006-01-02")
	if got.From != wantFrom || got.To != now.Format("2006-01-02") {
		t.Fatalf("range = %s..%s, want %s..today", got.From, got.To, wantFrom)
	}
}
