package store

import (
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// failedForSignIn makes an automatic run that failed with the auth error and is
// scheduled for a retry at failedAt plus SignInRetryInterval.
func failedForSignIn(t *testing.T, s *Store, failedAt time.Time) (model.DisplayID, string) {
	t.Helper()
	id := autoStartTask(t, s, "AAA")
	r, _, err := s.StartRefinementOn(t.Context(), model.RefineAutoActor, model.RefineBackendClaude, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FailRefinement(t.Context(), r.ID, model.RefineErrorAuth, "", "Refine failed: not signed in"); err != nil {
		t.Fatal(err)
	}
	if err := s.ScheduleSignInRetry(t.Context(), r.ID, failedAt); err != nil {
		t.Fatal(err)
	}
	return id, r.ID
}

func retryAt(t *testing.T, s *Store, rid string) *time.Time {
	t.Helper()
	var at *string
	if err := s.DB().QueryRow(`SELECT sign_in_retry_at FROM refinements WHERE id = ?`, rid).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if at == nil {
		return nil
	}
	got, err := parseTime(*at)
	if err != nil {
		t.Fatal(err)
	}
	return &got
}

func TestScheduleSignInRetryRecordsTheTimes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	failed := time.Now()
	id, rid := failedForSignIn(t, s, failed)

	at := retryAt(t, s, rid)
	if at == nil || at.Sub(failed.Add(SignInRetryInterval)).Abs() > time.Second {
		t.Fatalf("retry at = %v, want %v", at, failed.Add(SignInRetryInterval))
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || len(d.Refinements) != 1 || d.Refinements[0].SignInRetryAt == nil {
		t.Fatalf("refinements = %+v, %v; want the retry time on the card's row", d.Refinements, err)
	}
}

func TestScheduleSignInRetryIgnoresOtherFailures(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoStartTask(t, s, "AAA")
	r, _, err := s.StartRefinementOn(t.Context(), model.RefineAutoActor, model.RefineBackendClaude, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FailRefinement(t.Context(), r.ID, model.RefineErrorUsageLimit, "", "Refine failed: limit"); err != nil {
		t.Fatal(err)
	}
	if err := s.ScheduleSignInRetry(t.Context(), r.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if at := retryAt(t, s, r.ID); at != nil {
		t.Errorf("retry at = %v, want none for a usage limit failure", at)
	}
}

func TestTakeSignInRetriesReturnsOnlyDueTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	failed := time.Now()
	id, rid := failedForSignIn(t, s, failed)

	got, err := s.TakeSignInRetries(t.Context(), failed.Add(SignInRetryInterval-time.Minute), 10)
	if err != nil || len(got) != 0 {
		t.Fatalf("before the time: %v, %v; want none", got, err)
	}
	got, err = s.TakeSignInRetries(t.Context(), failed.Add(SignInRetryInterval+time.Second), 10)
	if err != nil || len(got) != 1 || got[0].RefinementID != rid || got[0].Task != id || got[0].Backend != model.RefineBackendClaude {
		t.Fatalf("after the time: %+v, %v; want the failed run", got, err)
	}
	if got, err = s.TakeSignInRetries(t.Context(), failed.Add(SignInRetryInterval+time.Second), 0); err != nil || len(got) != 0 {
		t.Fatalf("limit 0: %v, %v; want none", got, err)
	}
}

func TestTakeSignInRetriesSkipsTasksThatLeftAutoRefine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, setup string }{
		{"flag off", `UPDATE projects SET refine_auto_start = 0`},
		{"archived project", `UPDATE projects SET archived_at = '2026-01-01T00:00:00.000000000Z'`},
		{"todo status", `UPDATE tasks SET status_id = (SELECT id FROM statuses WHERE category = 'todo' LIMIT 1)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			failed := time.Now()
			failedForSignIn(t, s, failed)
			if _, err := s.DB().Exec(tc.setup); err != nil {
				t.Fatal(err)
			}
			got, err := s.TakeSignInRetries(t.Context(), failed.Add(time.Hour), 10)
			if err != nil || len(got) != 0 {
				t.Fatalf("got %v, %v; want none", got, err)
			}
		})
	}
}

func TestTakeSignInRetriesStopsAfterTheGiveUpTime(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	failed := time.Now()
	id, rid := failedForSignIn(t, s, failed)

	got, err := s.TakeSignInRetries(t.Context(), failed.Add(SignInGiveUp+time.Minute), 10)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want the run dropped", got, err)
	}
	if at := retryAt(t, s, rid); at != nil {
		t.Errorf("retry at = %v, want the schedule dropped", at)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	last := d.Comments[len(d.Comments)-1]
	if last.Body != RefineSignInStopComment || last.Actor != model.RefineAutoActor {
		t.Errorf("last comment = %q by %s, want the stop comment by the auto actor", last.Body, last.Actor)
	}
}

func TestStartSignInRetryReusesTheContextAndKeepsTheOrigin(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	failed := time.Now()
	id, rid := failedForSignIn(t, s, failed)
	due, err := s.TakeSignInRetries(t.Context(), failed.Add(time.Hour), 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %v, %v", due, err)
	}

	r, rc, err := s.StartSignInRetry(t.Context(), due[0])
	if err != nil {
		t.Fatal(err)
	}
	if r.State != model.RefinementRunning || r.Actor != model.RefineAutoActor || r.Backend != model.RefineBackendClaude || rc.DisplayID != id.String() {
		t.Errorf("retry = %+v, context = %+v", r, rc)
	}
	var origin string
	if err := s.DB().QueryRow(`SELECT sign_in_origin FROM refinements WHERE id = ?`, r.ID).Scan(&origin); err != nil || origin != rid {
		t.Errorf("origin = %q, %v, want %q", origin, err, rid)
	}
	if at := retryAt(t, s, rid); at != nil {
		t.Errorf("retry at = %v, want it cleared while the retry runs", at)
	}
	// The same schedule cannot start a second retry.
	if _, _, err := s.StartSignInRetry(t.Context(), due[0]); err == nil {
		t.Error("second StartSignInRetry succeeded, want an error")
	}
}

func TestManualStartCancelsThePendingRetry(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id, rid := failedForSignIn(t, s, time.Now())
	if _, _, err := s.StartRefinementOn(t.Context(), "owner", model.RefineBackendClaude, id); err != nil {
		t.Fatal(err)
	}
	if at := retryAt(t, s, rid); at != nil {
		t.Errorf("retry at = %v, want the owner's run to cancel it", at)
	}
}

func TestAbandonSignInRetryDeletesTheRunAndSchedulesAgain(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	failed := time.Now()
	id, rid := failedForSignIn(t, s, failed)
	due, _ := s.TakeSignInRetries(t.Context(), failed.Add(time.Hour), 10)
	r, _, err := s.StartSignInRetry(t.Context(), due[0])
	if err != nil {
		t.Fatal(err)
	}
	comments := func() int {
		d, err := s.GetTask(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return len(d.Comments)
	}
	before := comments()

	retried := failed.Add(time.Hour)
	if err := s.AbandonSignInRetry(t.Context(), r.ID, retried); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || len(d.Refinements) != 1 || d.Refinements[0].ID != rid || d.Refinements[0].State != model.RefinementFailed {
		t.Fatalf("refinements = %+v, %v; want only the original failed run", d.Refinements, err)
	}
	if at := retryAt(t, s, rid); at == nil || at.Sub(retried.Add(SignInRetryInterval)).Abs() > time.Second {
		t.Errorf("retry at = %v, want %v", at, retried.Add(SignInRetryInterval))
	}
	if after := comments(); after != before {
		t.Errorf("comments %d -> %d, want no new comment for a failed retry", before, after)
	}
}

func TestAbandonSignInRetryStopsAfterTheGiveUpTime(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	failed := time.Now()
	id, rid := failedForSignIn(t, s, failed)
	due, _ := s.TakeSignInRetries(t.Context(), failed.Add(time.Hour), 10)
	r, _, err := s.StartSignInRetry(t.Context(), due[0])
	if err != nil {
		t.Fatal(err)
	}

	if err := s.AbandonSignInRetry(t.Context(), r.ID, failed.Add(SignInGiveUp+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if at := retryAt(t, s, rid); at != nil {
		t.Errorf("retry at = %v, want none after the give up time", at)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if last := d.Comments[len(d.Comments)-1]; last.Body != RefineSignInStopComment {
		t.Errorf("last comment = %q, want the stop comment", last.Body)
	}
}

func TestAbandonSignInRetryRejectsOtherRuns(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	id := autoStartTask(t, s, "AAA")
	r, _, err := s.StartRefinementOn(t.Context(), model.RefineAutoActor, model.RefineBackendClaude, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AbandonSignInRetry(t.Context(), r.ID, time.Now()); err == nil {
		t.Error("AbandonSignInRetry on a plain run succeeded, want an error")
	}
}
