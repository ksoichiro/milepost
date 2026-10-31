package store

import (
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

func linkedPR(t *testing.T, s *Store) (model.DisplayID, model.PullRequest) {
	t.Helper()
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("GetTask: %v, %+v", err, d)
	}
	return id, d.PullRequests[0]
}

func TestLinkPullRequestStartsWatch(t *testing.T) {
	s := newTestStore(t)
	_, pr := linkedPR(t, s)
	want := time.Now().Add(30 * time.Minute)
	if pr.WatchUntil == nil || pr.WatchUntil.Sub(want).Abs() > time.Minute || !pr.Watching {
		t.Errorf("WatchUntil = %v, Watching = %v", pr.WatchUntil, pr.Watching)
	}
	if pr.State != nil || pr.Checks != nil || pr.Mergeable != nil || pr.CheckedAt != nil || pr.IsDraft {
		t.Errorf("status should be empty: %+v", pr)
	}
}

func TestLinkPullRequestAgainRestartsWatch(t *testing.T) {
	s := newTestStore(t)
	id, pr := linkedPR(t, s)
	past := formatTime(time.Now().Add(-time.Hour))
	if _, err := s.DB().Exec(`UPDATE pull_requests SET watch_until = ? WHERE id = ?`, past, pr.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPullRequest(t.Context(), pr.ID)
	if err != nil || got.Watching {
		t.Fatalf("expired watch: %+v, %v", got, err)
	}
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL}); err != nil {
		t.Fatal(err)
	}
	if got, err = s.GetPullRequest(t.Context(), pr.ID); err != nil || !got.Watching {
		t.Errorf("Watching = false after relink: %+v, %v", got, err)
	}
}

func TestLinkPullRequestWatchOff(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetPRWatchMinutes(t.Context(), "me", 0); err != nil {
		t.Fatal(err)
	}
	_, pr := linkedPR(t, s)
	if pr.WatchUntil != nil || pr.Watching {
		t.Errorf("WatchUntil = %v, Watching = %v", pr.WatchUntil, pr.Watching)
	}
}

func TestRecordPullRequestCheck(t *testing.T) {
	s := newTestStore(t)
	id, pr := linkedPR(t, s)
	before, _ := s.GetTask(t.Context(), id)
	acts := countRows(t, s, `SELECT COUNT(*) FROM activity`)
	evs := countRows(t, s, `SELECT COUNT(*) FROM events`)

	at := time.Now().Add(time.Minute).UTC()
	c := model.PRCheck{State: "OPEN", IsDraft: true, Checks: "failing", Mergeable: "MERGEABLE"}
	if err := s.RecordPullRequestCheck(t.Context(), pr.ID, c, at); err != nil {
		t.Fatal(err)
	}
	after, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got := after.PullRequests[0]
	if got.State == nil || *got.State != "OPEN" || got.Checks == nil || *got.Checks != "failing" ||
		got.Mergeable == nil || *got.Mergeable != "MERGEABLE" || !got.IsDraft {
		t.Errorf("status = %+v", got)
	}
	if got.CheckedAt == nil || got.CheckedAt.Sub(at).Abs() > time.Millisecond {
		t.Errorf("CheckedAt = %v, want %v", got.CheckedAt, at)
	}
	if !got.Watching {
		t.Errorf("an open pull request stays watched")
	}
	if !after.UpdatedAt.Equal(before.UpdatedAt) || !got.UpdatedAt.Equal(pr.UpdatedAt) {
		t.Errorf("updated_at changed: task %v -> %v, pr %v -> %v", before.UpdatedAt, after.UpdatedAt, pr.UpdatedAt, got.UpdatedAt)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity`); n != acts {
		t.Errorf("activity rows %d -> %d", acts, n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events`); n != evs {
		t.Errorf("event rows %d -> %d", evs, n)
	}
}

func TestRecordPullRequestCheckMergedStopsWatch(t *testing.T) {
	for _, state := range []string{"MERGED", "CLOSED"} {
		s := newTestStore(t)
		_, pr := linkedPR(t, s)
		if err := s.RecordPullRequestCheck(t.Context(), pr.ID, model.PRCheck{State: state}, time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetPullRequest(t.Context(), pr.ID)
		if err != nil || got.WatchUntil != nil || got.Watching {
			t.Errorf("%s: %+v, %v", state, got, err)
		}
	}
}

func TestRecordPullRequestCheckMissingRow(t *testing.T) {
	s := newTestStore(t)
	if err := s.RecordPullRequestCheck(t.Context(), "nope", model.PRCheck{State: "OPEN"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM pull_requests`); n != 0 {
		t.Errorf("rows = %d", n)
	}
}

func TestListWatchedPullRequests(t *testing.T) {
	s := newTestStore(t)
	id, first := linkedPR(t, s)
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/34"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE pull_requests SET watch_until = ? WHERE id = ?`,
		formatTime(time.Now().Add(-time.Hour)), first.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListWatchedPullRequests(t.Context(), time.Now())
	if err != nil || len(list) != 1 || list[0].Number != 34 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := s.StopPullRequestWatch(t.Context(), list[0].ID); err != nil {
		t.Fatal(err)
	}
	if list, err = s.ListWatchedPullRequests(t.Context(), time.Now()); err != nil || len(list) != 0 {
		t.Errorf("after stop: %+v, %v", list, err)
	}
	if err := s.StopPullRequestWatch(t.Context(), "nope"); err != nil {
		t.Errorf("missing row: %v", err)
	}
	if _, err := s.GetPullRequest(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetPullRequest missing: %v", err)
	}
}

func TestListTasksPRBadges(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, title := range []string{"a", "b", "c"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/34"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil || len(d.PullRequests) != 2 {
		t.Fatalf("GetTask: %v, %+v", err, d)
	}
	c := model.PRCheck{State: "OPEN", Checks: "failing", Mergeable: "MERGEABLE"}
	if err := s.RecordPullRequestCheck(t.Context(), d.PullRequests[0].ID, c, time.Now()); err != nil {
		t.Fatal(err)
	}

	page, err := s.ListTasks(t.Context(), model.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.Task{}
	for _, task := range page.Items {
		byID[task.DisplayID] = task
	}
	b := byID["MOD-1"].PRBadges
	if len(b) != 2 || b[0].Number != 33 || b[1].Number != 34 {
		t.Fatalf("MOD-1 badges = %+v", b)
	}
	if b[0].URL != prURL || b[0].State == nil || *b[0].State != "OPEN" || b[0].Checks == nil || *b[0].Checks != "failing" ||
		b[0].Mergeable == nil || *b[0].Mergeable != "MERGEABLE" || !b[0].Watching || b[0].CheckedAt == nil {
		t.Errorf("first badge = %+v", b[0])
	}
	if b[1].State != nil || b[1].Checks != nil || !b[1].Watching || b[1].CheckedAt != nil {
		t.Errorf("unchecked badge = %+v", b[1])
	}
	for _, d := range []string{"MOD-2", "MOD-3"} {
		if got := byID[d].PRBadges; got == nil || len(got) != 0 {
			t.Errorf("%s badges = %#v, want non-nil empty", d, got)
		}
	}
}
