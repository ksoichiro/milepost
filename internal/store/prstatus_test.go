package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	s := newTestStore(t)
	if err := s.RecordPullRequestCheck(t.Context(), "nope", model.PRCheck{State: "OPEN"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM pull_requests`); n != 0 {
		t.Errorf("rows = %d", n)
	}
}

func TestListWatchedPullRequests(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestRecordCheckStoresHead(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, pr := linkedPR(t, s)
	if err := s.RecordPullRequestCheck(t.Context(), pr.ID, model.PRCheck{State: "OPEN", HeadSHA: "h1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPullRequest(t.Context(), pr.ID)
	if err != nil || got.HeadSHA != "h1" {
		t.Errorf("HeadSHA = %q, %v", got.HeadSHA, err)
	}
}

func TestSaveReactionRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, pr := linkedPR(t, s)
	asked := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	hold := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	want := model.PRReaction{RerunSHA: "r1", FixRequests: 2, ResolveRequests: 3, ResolveRequestedAt: &asked,
		ResolveHead: "h9", StaleConflictReads: 4, FixRequestedAt: &asked, FixHead: "h8", StaleFixReads: 1, HoldUntil: &hold}
	if err := s.SavePullRequestReaction(t.Context(), pr.ID, want); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPullRequest(t.Context(), pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Reaction, want) {
		t.Errorf("Reaction = %+v, want %+v", got.Reaction, want)
	}
}

func TestHoldKeepsWatched(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, pr := linkedPR(t, s)
	hold := time.Now().Add(time.Hour)
	if _, err := s.DB().Exec(`UPDATE pull_requests SET watch_until = ? WHERE id = ?`,
		formatTime(time.Now().Add(-time.Hour)), pr.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePullRequestReaction(t.Context(), pr.ID, model.PRReaction{HoldUntil: &hold}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListWatchedPullRequests(t.Context(), time.Now())
	if err != nil || len(list) != 1 || list[0].Watching {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := s.RecordPullRequestCheck(t.Context(), pr.ID, model.PRCheck{State: "MERGED"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetPullRequest(t.Context(), pr.ID)
	if got.Reaction.HoldUntil != nil {
		t.Errorf("HoldUntil = %v after merge", got.Reaction.HoldUntil)
	}
	if list, _ := s.ListWatchedPullRequests(t.Context(), time.Now()); len(list) != 0 {
		t.Errorf("merged pull request still listed: %+v", list)
	}
}

func TestRestartWatchNoopWhenOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, pr := linkedPR(t, s)
	if err := s.SetPRWatchMinutes(t.Context(), "me", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE pull_requests SET watch_until = NULL WHERE id = ?`, pr.ID); err != nil {
		t.Fatal(err)
	}
	if on, err := s.RestartPullRequestWatch(t.Context(), pr.ID); err != nil || on {
		t.Fatalf("restart = %v, %v, want watching off", on, err)
	}
	if got, _ := s.GetPullRequest(t.Context(), pr.ID); got.WatchUntil != nil {
		t.Errorf("WatchUntil = %v", got.WatchUntil)
	}
}

// reactionFixture builds task A (session S1 live, PR a1 open, PR a2 merged)
// and task B (session S2 finished owning b1 by agent_id, session S3 live
// owning b2 by branch) in one project.
type reactionFixture struct {
	taskA, taskB model.DisplayID
	s1, s2, s3   *model.AgentSession
	a1, a2       string
	b1, b2       string
}

func newReactionFixture(t *testing.T, s *Store) reactionFixture {
	t.Helper()
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	f := reactionFixture{taskA: mustDisplayID(t, "MOD-1"), taskB: mustDisplayID(t, "MOD-2")}
	mk := func(id model.DisplayID, branch string) *model.AgentSession {
		a, err := s.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
			ConversationID: "11111111-1111-1111-1111-111111111111", Branch: branch})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	link := func(id model.DisplayID, n int, branch, agent string) string {
		_, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{
			URL: fmt.Sprintf("https://github.com/o/r/pull/%d", n), Branch: branch, AgentID: agent})
		if err != nil {
			t.Fatal(err)
		}
		var prID string
		if err := s.DB().QueryRow(`SELECT id FROM pull_requests WHERE number = ?`, n).Scan(&prID); err != nil {
			t.Fatal(err)
		}
		return prID
	}
	f.s1 = mk(f.taskA, "ba")
	f.s2 = mk(f.taskB, "b2old")
	setState(t, s, f.s2.ID, model.AgentFinished)
	f.s3 = mk(f.taskB, "bb")
	f.a1 = link(f.taskA, 1, "ba", "")
	f.a2 = link(f.taskA, 2, "ba", "")
	f.b1 = link(f.taskB, 3, "", f.s2.ID)
	f.b2 = link(f.taskB, 4, "bb", "")
	if err := s.RecordPullRequestCheck(t.Context(), f.a2, model.PRCheck{State: "MERGED"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Expire every watch so a restart is visible.
	if _, err := s.DB().Exec(`UPDATE pull_requests SET watch_until = ?`, formatTime(time.Now().Add(-time.Hour))); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRestartSiblings(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	f := newReactionFixture(t, s)
	a1, err := s.GetPullRequest(t.Context(), f.a1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RestartSiblingPullRequestWatches(t.Context(), a1.TaskID, f.a1); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{f.a1: false, f.a2: false, f.b1: false, f.b2: true} {
		got, err := s.GetPullRequest(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Watching != want {
			t.Errorf("pr %s Watching = %v, want %v", id, got.Watching, want)
		}
	}
}

func TestPullRequestOwner(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	f := newReactionFixture(t, s)

	owner, done, err := s.PullRequestOwner(t.Context(), f.a1)
	if err != nil || owner == nil || owner.ID != f.s1.ID || done {
		t.Errorf("by branch: %+v, %v, %v", owner, done, err)
	}
	owner, _, err = s.PullRequestOwner(t.Context(), f.b2)
	if err != nil || owner == nil || owner.ID != f.s3.ID {
		t.Errorf("task B by branch: %+v, %v", owner, err)
	}
	// b1 is owned by agent_id of the finished session only.
	if owner, _, err = s.PullRequestOwner(t.Context(), f.b1); err != nil || owner != nil {
		t.Errorf("finished owner: %+v, %v", owner, err)
	}
	// By agent_id with a live session.
	if _, err := s.DB().Exec(`UPDATE pull_requests SET branch = '', agent_id = ? WHERE id = ?`, f.s3.ID, f.b1); err != nil {
		t.Fatal(err)
	}
	if owner, _, err = s.PullRequestOwner(t.Context(), f.b1); err != nil || owner == nil || owner.ID != f.s3.ID {
		t.Errorf("by agent_id: %+v, %v", owner, err)
	}
	// A Done task.
	if _, err := s.DB().Exec(`UPDATE tasks SET status_id = (SELECT st.id FROM statuses st
		WHERE st.project_id = tasks.project_id AND st.category = 'done' LIMIT 1) WHERE number = 1`); err != nil {
		t.Fatal(err)
	}
	if _, done, err = s.PullRequestOwner(t.Context(), f.a1); err != nil || !done {
		t.Errorf("done flag = %v, %v", done, err)
	}
}

func TestAgentTurnEndedAfter(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	before := time.Now().Add(-time.Minute)
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, before); err != nil || ok {
		t.Fatalf("no result yet: %v, %v", ok, err)
	}
	// The turn running when the message was sent ends before claude reads
	// the message: its result is not the end of the message's turn.
	mustAppend(t, s, a.ID, claudeEvent(1, "result/success", `{"type":"result"}`))
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, before); err != nil || ok {
		t.Errorf("result before the message: %v, %v", ok, err)
	}
	mustAppend(t, s, a.ID, model.AgentEvent{Seq: 2, Source: "owner", Type: "user", Payload: []byte(`{"type":"user"}`)})
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, before); err != nil || ok {
		t.Errorf("message without result: %v, %v", ok, err)
	}
	mustAppend(t, s, a.ID, claudeEvent(3, "result/success", `{"type":"result"}`))
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, before); err != nil || !ok {
		t.Errorf("result after the message: %v, %v", ok, err)
	}
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, time.Now().Add(time.Minute)); err != nil || ok {
		t.Errorf("result before t: %v, %v", ok, err)
	}
}

// A result right after the message does not end the work while the session
// still runs: claude emits an empty result when a message arrives during a
// background wait and then carries on. Giving up on that reading would mark
// a working agent as needing the owner.
func TestAgentTurnEndedAfterWhileRunning(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	before := time.Now().Add(-time.Minute)
	mustAppend(t, s, a.ID, stateEvent(1, "running"),
		model.AgentEvent{Seq: 2, Source: "owner", Type: "user", Payload: []byte(`{"type":"user"}`)},
		claudeEvent(3, "result/success", `{"type":"result","subtype":"success"}`))
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, before); err != nil || ok {
		t.Fatalf("result while still running: %v, %v", ok, err)
	}
	mustAppend(t, s, a.ID, stateEvent(4, "idle"))
	if ok, err := s.AgentTurnEndedAfter(t.Context(), a.ID, before); err != nil || !ok {
		t.Errorf("result then idle: %v, %v", ok, err)
	}
}

const (
	branchSHA1 = "1111111111111111111111111111111111111111"
	branchSHA2 = "2222222222222222222222222222222222222222"
)

func branchHead(t *testing.T, s *Store, taskID, branch string) (string, string) {
	t.Helper()
	var sha, merge string
	if err := s.DB().QueryRow(`SELECT head_sha, merge_commit FROM task_branches tb JOIN tasks t ON t.id = tb.task_id
		WHERE t.number = 1 AND tb.branch = ?`, branch).Scan(&sha, &merge); err != nil {
		t.Fatalf("read branch %s of %s: %v", branch, taskID, err)
	}
	return sha, merge
}

// A check that reads the pull request head copies it to the task's branch
// record, so a dependent task can start before the prerequisite finishes. It
// follows later pushes and clears the merge commit computed for the old SHA.
func TestRecordPullRequestCheckUpdatesBranchHead(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	ctx := t.Context()
	if _, err := s.RecordBranch(ctx, "me", id, model.RecordBranchInput{Branch: "feat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkPullRequest(ctx, "me", id, model.LinkPullRequestInput{URL: prURL, Branch: "feat"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	prID := d.PullRequests[0].ID
	if sha, _ := branchHead(t, s, "MOD-1", "feat"); sha != "" {
		t.Fatalf("head before any check = %q", sha)
	}
	if err := s.RecordPullRequestCheck(ctx, prID, model.PRCheck{State: "OPEN", HeadSHA: branchSHA1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if sha, _ := branchHead(t, s, "MOD-1", "feat"); sha != branchSHA1 {
		t.Errorf("head after first check = %q", sha)
	}
	if _, err := s.DB().Exec(`UPDATE task_branches SET merge_commit = 'abc1234'`); err != nil {
		t.Fatal(err)
	}
	// Same SHA: the merge commit stays.
	if err := s.RecordPullRequestCheck(ctx, prID, model.PRCheck{State: "OPEN", HeadSHA: branchSHA1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, merge := branchHead(t, s, "MOD-1", "feat"); merge != "abc1234" {
		t.Errorf("merge commit = %q, want kept", merge)
	}
	// A push: new SHA, merge commit cleared.
	if err := s.RecordPullRequestCheck(ctx, prID, model.PRCheck{State: "OPEN", HeadSHA: branchSHA2}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if sha, merge := branchHead(t, s, "MOD-1", "feat"); sha != branchSHA2 || merge != "" {
		t.Errorf("after push: head = %q, merge = %q", sha, merge)
	}
	// An empty or malformed head never erases the recorded one.
	for _, h := range []string{"", "not-hex"} {
		if err := s.RecordPullRequestCheck(ctx, prID, model.PRCheck{State: "OPEN", HeadSHA: h}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if sha, _ := branchHead(t, s, "MOD-1", "feat"); sha != branchSHA2 {
			t.Errorf("head after check with %q = %q", h, sha)
		}
	}
	// The watcher is not an edit: no activity for the branch update.
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM activity WHERE field = 'branch'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("branch activity rows = %d, want 1 (from RecordBranch only)", n)
	}
}

// A pull request without a recorded branch row (made outside a milepost session)
// leaves task_branches alone: milepost does not invent a branch from it.
func TestRecordPullRequestCheckWithoutBranchRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	ctx := t.Context()
	for _, branch := range []string{"", "other"} {
		if _, err := s.LinkPullRequest(ctx, "me", id, model.LinkPullRequestInput{URL: prURL, Branch: branch}); err != nil {
			t.Fatal(err)
		}
		d, err := s.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.RecordPullRequestCheck(ctx, d.PullRequests[0].ID, model.PRCheck{State: "OPEN", HeadSHA: branchSHA1}, time.Now()); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM task_branches`).Scan(&n); err != nil || n != 0 {
			t.Errorf("branch %q: task_branches rows = %d, err = %v", branch, n, err)
		}
	}
}
