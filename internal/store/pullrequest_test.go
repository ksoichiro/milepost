package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestNormalizePRURL(t *testing.T) {
	t.Parallel()
	const canon = "https://github.com/o/r/pull/33"
	ok := map[string]int64{
		canon:                            33,
		canon + "/":                      33,
		canon + "/files":                 33,
		canon + "?x=1#y":                 33,
		"  " + canon + "  ":              33,
		"http://example.com/a/pull/7":    7,
		"https://GitHub.com/o/r/pull/33": 33,
	}
	for in, num := range ok {
		got, n, err := NormalizePRURL(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		want := canon
		if in == "http://example.com/a/pull/7" {
			want = in
		}
		if got != want || n != num {
			t.Errorf("%q = %q, %d; want %q, %d", in, got, n, want, num)
		}
	}
	for _, in := range []string{"ftp://github.com/o/r/pull/1", "https://github.com/o/r/issues/3",
		"https://github.com/o/r/pull/abc", ""} {
		if _, _, err := NormalizePRURL(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err = %v, want ErrInvalid", in, err)
		}
	}
}

const prURL = "https://github.com/o/r/pull/33"

func countRows(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLinkPullRequest(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	created, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL, Branch: "b1", AgentID: "a1"})
	if err != nil || !created {
		t.Fatalf("created = %v, err %v", created, err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.PullRequests) != 1 {
		t.Fatalf("PRs = %+v", d.PullRequests)
	}
	pr := d.PullRequests[0]
	if pr.URL != prURL || pr.Number != 33 || pr.Branch != "b1" || pr.AgentID != "a1" || pr.Actor != "me" || pr.TaskID != task.ID {
		t.Errorf("pr = %+v", pr)
	}
	var newV, payload string
	if err := s.DB().QueryRow(`SELECT new_value FROM activity WHERE task_id = ? AND field = 'pull_request'`, task.ID).Scan(&newV); err != nil || newV != prURL {
		t.Errorf("activity new_value = %q, %v", newV, err)
	}
	if err := s.DB().QueryRow(`SELECT payload FROM events WHERE type = 'pull_request.added' AND task_id = ?`, task.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	want := `{"display_id":"MOD-1","number":33,"url":"` + prURL + `"}`
	if payload != want {
		t.Errorf("payload = %s, want %s", payload, want)
	}
}

func TestLinkPullRequestAgainUpdates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL, Branch: "b1", AgentID: "a1"}); err != nil {
		t.Fatal(err)
	}
	created, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL + "/files", Branch: "b2"})
	if err != nil || created {
		t.Fatalf("created = %v, err %v", created, err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.PullRequests) != 1 || d.PullRequests[0].Branch != "b2" || d.PullRequests[0].AgentID != "a1" {
		t.Errorf("PRs = %+v", d.PullRequests)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE task_id = ? AND field = 'pull_request'`, task.ID); n != 1 {
		t.Errorf("activity rows = %d, want 1", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type LIKE 'pull_request.%'`); n != 1 {
		t.Errorf("events = %d, want 1", n)
	}
}

func TestLinkPullRequestSameURLTwoTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "y"})
	for _, d := range []string{"MOD-1", "MOD-2"} {
		if _, err := s.LinkPullRequest(t.Context(), "me", mustDisplayID(t, d), model.LinkPullRequestInput{URL: prURL}); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetTask(t.Context(), mustDisplayID(t, d))
		if err != nil || len(got.PullRequests) != 1 {
			t.Errorf("%s: %+v, %v", d, got, err)
		}
	}
}

func TestUnlinkPullRequest(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "y"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL}); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetTask(t.Context(), id)
	prID := d.PullRequests[0].ID
	if err := s.UnlinkPullRequest(t.Context(), "me", mustDisplayID(t, "MOD-2"), prID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other task: err = %v, want ErrNotFound", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM pull_requests`); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	if err := s.UnlinkPullRequest(t.Context(), "me", id, prID); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM pull_requests`); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
	var oldV string
	if err := s.DB().QueryRow(`SELECT old_value FROM activity WHERE task_id = ? AND field = 'pull_request' AND new_value IS NULL`, task.ID).Scan(&oldV); err != nil || oldV != prURL {
		t.Errorf("activity old_value = %q, %v", oldV, err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'pull_request.removed' AND task_id = ?`, task.ID); n != 1 {
		t.Errorf("removed events = %d, want 1", n)
	}
}

func TestDeleteTaskRemovesPullRequests(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	if _, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{URL: prURL}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTask(t.Context(), "me", id); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM pull_requests`); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
}
