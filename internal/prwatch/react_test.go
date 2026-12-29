package prwatch_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
	"github.com/ksoichiro/milepost/internal/store"
)

type sent struct{ session, text string }

// fakeSender records messages. With block set, Send waits for it to be
// closed first; with err set, Send fails after recording.
type fakeSender struct {
	mu    sync.Mutex
	msgs  []sent
	err   error
	block chan struct{}
}

func (f *fakeSender) Send(_ context.Context, sessionID, text string, _ []string) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, sent{sessionID, text})
	return f.err
}

func (f *fakeSender) got() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.msgs...)
}

type fakeRerunner struct {
	mu    sync.Mutex
	calls [][]int64
	err   error
}

func (f *fakeRerunner) Rerun(_ context.Context, _ string, runIDs []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, runIDs)
	return f.err
}

func (f *fakeRerunner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type reactEnv struct {
	st      *store.Store
	session *model.AgentSession
	f       *fakeChecker
	snd     *fakeSender
	rr      *fakeRerunner
	w       *prwatch.Watcher
	prs     map[int]model.PullRequest
}

// newReactEnv has task MOD-1 with a live session owning pull requests ns,
// and a watcher with reactions enabled.
func newReactEnv(t *testing.T, ns ...int) *reactEnv {
	t.Helper()
	st := openStore(t)
	if _, err := st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := st.CreateAgentSession(t.Context(), "tester", id, model.NewAgentSession{
		ConversationID: "11111111-1111-1111-1111-111111111111", Branch: "fuda/mod-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range ns {
		if _, err := st.LinkPullRequest(t.Context(), "tester", id, model.LinkPullRequestInput{URL: prURL(n), AgentID: a.ID}); err != nil {
			t.Fatal(err)
		}
	}
	e := &reactEnv{st: st, session: a, f: &fakeChecker{results: map[string]result{}}, snd: &fakeSender{}, rr: &fakeRerunner{}}
	// The clock lags a little so that events stored right after a reaction
	// are strictly newer than the reaction's timestamps.
	e.w = prwatch.New(t.Context(), st, e.f, func() time.Time { return time.Now().Add(-time.Second) })
	e.w.EnableReactions(e.snd, e.rr)
	e.prs = loadPRs(t, st)
	return e
}

func (e *reactEnv) set(n int, c model.PRCheck) {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	e.f.results[prURL(n)] = result{c: c}
}

func (e *reactEnv) read(t *testing.T, n int, c model.PRCheck) {
	t.Helper()
	e.set(n, c)
	e.w.Tick(t.Context())
}

// expireWatches ends every watch window, so Refresh checks the pull requests.
func (e *reactEnv) expireWatches(t *testing.T) {
	t.Helper()
	if _, err := e.st.DB().Exec(`UPDATE pull_requests SET watch_until = ?`,
		time.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000000000Z07:00")); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never happened", what)
}

func (e *reactEnv) pr(t *testing.T, n int) *model.PullRequest {
	t.Helper()
	p, err := e.st.GetPullRequest(t.Context(), e.prs[n].ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func failing(head string, runs ...int64) model.PRCheck {
	return model.PRCheck{State: model.PRStateOpen, Checks: model.PRChecksFailing, Mergeable: model.PRMergeable,
		HeadSHA: head, BaseRef: "main", FailedRuns: runs}
}

func TestReactFailingRerunsThenRequestsFix(t *testing.T) {
	e := newReactEnv(t, 1)
	e.read(t, 1, failing("a", 11))
	if e.rr.count() != 1 {
		t.Fatalf("reruns = %d, want 1", e.rr.count())
	}
	if got := e.snd.got(); len(got) != 0 {
		t.Fatalf("messages after rerun = %+v", got)
	}
	if c := e.pr(t, 1).Checks; c == nil || *c != model.PRChecksPending {
		t.Errorf("stored checks = %v, want pending", c)
	}

	e.read(t, 1, failing("a", 11))
	if e.rr.count() != 1 {
		t.Errorf("reruns = %d, want still 1", e.rr.count())
	}
	got := e.snd.got()
	if len(got) != 1 || got[0].session != e.session.ID ||
		!strings.HasPrefix(got[0].text, "milepost: CI is failing on "+prURL(1)) {
		t.Fatalf("messages = %+v", got)
	}
	p := e.pr(t, 1)
	if p.Reaction.FixRequests != 1 || p.Reaction.HoldUntil == nil {
		t.Errorf("reaction = %+v", p.Reaction)
	}
}

func TestReactRerunErrorRequestsFix(t *testing.T) {
	e := newReactEnv(t, 1)
	e.rr.err = context.DeadlineExceeded
	e.read(t, 1, failing("a", 11))
	got := e.snd.got()
	if len(got) != 1 || !strings.Contains(got[0].text, "CI is failing") {
		t.Fatalf("messages = %+v", got)
	}
	if r := e.pr(t, 1).Reaction; r.FixRequests != 1 || r.RerunSHA != "a" {
		t.Errorf("reaction = %+v", r)
	}
}

func TestReactPassingReports(t *testing.T) {
	e := newReactEnv(t, 1)
	pending := model.PRCheck{State: model.PRStateOpen, Checks: model.PRChecksPending, Mergeable: model.PRMergeable, HeadSHA: "a"}
	e.read(t, 1, pending)
	if got := e.snd.got(); len(got) != 0 {
		t.Fatalf("messages after pending = %+v", got)
	}
	passing := pending
	passing.Checks = model.PRChecksPassing
	e.read(t, 1, passing)
	got := e.snd.got()
	if len(got) != 1 || got[0].text != "milepost: CI passed on "+prURL(1)+". No action is needed unless something is left to do." {
		t.Fatalf("messages = %+v", got)
	}
}

func TestReactConflictResolvesAndEscalates(t *testing.T) {
	e := newReactEnv(t, 1)
	conflict := model.PRCheck{State: model.PRStateOpen, Checks: model.PRChecksPassing, Mergeable: model.PRConflicting,
		HeadSHA: "a", BaseRef: "main"}
	e.read(t, 1, conflict)
	got := e.snd.got()
	want := "milepost: " + prURL(1) + " conflicts with its base branch. Fetch and merge origin/main (do not rebase), resolve the conflicts, run the tests, commit and push."
	if len(got) != 1 || got[0].text != want {
		t.Fatalf("messages = %+v", got)
	}
	if r := e.pr(t, 1).Reaction; r.HoldUntil == nil || r.ResolveRequestedAt == nil {
		t.Fatalf("reaction = %+v", r)
	}
	// The host records the delivered request, then the turn ends.
	if _, err := e.st.AppendAgentEvents(t.Context(), e.session.ID, []model.AgentEvent{
		{Seq: 1, Source: "owner", Type: "user", Payload: []byte(`{"type":"user"}`)},
		{Seq: 2, Source: "claude", Type: "result/success", Payload: []byte(`{"type":"result"}`)}}); err != nil {
		t.Fatal(err)
	}
	e.read(t, 1, conflict)
	e.read(t, 1, conflict)
	if got := e.snd.got(); len(got) != 1 {
		t.Errorf("messages = %+v, want only the resolve request", got)
	}
	a, err := e.st.GetAgentSession(t.Context(), e.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Attention != model.AttentionConflict {
		t.Errorf("attention = %q", a.Attention)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	cs, err := e.st.ListComments(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	wantC := "milepost stopped asking the agent to resolve the conflict on " + prURL(1) + "."
	if len(cs) != 1 || cs[0].Body != wantC {
		t.Errorf("comments = %+v", cs)
	}
	if r := e.pr(t, 1).Reaction; r.HoldUntil != nil {
		t.Errorf("hold after attention = %v", r.HoldUntil)
	}
	// A marked session gets nothing more.
	e.read(t, 1, failing("b", 12))
	if e.rr.count() != 0 || len(e.snd.got()) != 1 {
		t.Errorf("reacted to a marked session: reruns %d, messages %+v", e.rr.count(), e.snd.got())
	}
}

func TestReactFixTurnEndsWithoutPushAsksOwner(t *testing.T) {
	e := newReactEnv(t, 1)
	// No failed runs to rerun: the first failing reading asks for a fix.
	e.read(t, 1, failing("a"))
	if got := e.snd.got(); len(got) != 1 {
		t.Fatalf("messages = %+v", got)
	}
	r := e.pr(t, 1).Reaction
	if r.FixRequestedAt == nil || r.FixHead != "a" {
		t.Fatalf("reaction = %+v", r)
	}
	// While the turn runs, readings change nothing.
	e.read(t, 1, failing("a"))
	if r := e.pr(t, 1).Reaction; r.StaleFixReads != 0 {
		t.Fatalf("stale reads before the turn ended = %d", r.StaleFixReads)
	}
	// The host records the delivered request, then the turn ends without a push.
	if _, err := e.st.AppendAgentEvents(t.Context(), e.session.ID, []model.AgentEvent{
		{Seq: 1, Source: "owner", Type: "user", Payload: []byte(`{"type":"user"}`)},
		{Seq: 2, Source: "claude", Type: "result/success", Payload: []byte(`{"type":"result"}`)}}); err != nil {
		t.Fatal(err)
	}
	e.read(t, 1, failing("a"))
	if r := e.pr(t, 1).Reaction; r.StaleFixReads != 1 {
		t.Fatalf("stale reads after the first read = %d", r.StaleFixReads)
	}
	if a, err := e.st.GetAgentSession(t.Context(), e.session.ID); err != nil || a.Attention != "" {
		t.Fatalf("attention after one read = %q, %v", a.Attention, err)
	}
	e.read(t, 1, failing("a"))
	a, err := e.st.GetAgentSession(t.Context(), e.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Attention != model.AttentionCIFailing {
		t.Errorf("attention = %q", a.Attention)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	cs, err := e.st.ListComments(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := "milepost asked the agent to fix CI on " + prURL(1) + ", but its turn ended without a push and CI is still failing."
	if len(cs) != 1 || cs[0].Body != want {
		t.Errorf("comments = %+v", cs)
	}
	if got := e.snd.got(); len(got) != 1 {
		t.Errorf("messages = %+v, want only the fix request", got)
	}
	if r := e.pr(t, 1).Reaction; r.HoldUntil != nil {
		t.Errorf("hold after attention = %v", r.HoldUntil)
	}
}

func TestReactSkipsFinishedSessionAndDoneTask(t *testing.T) {
	t.Run("finished session", func(t *testing.T) {
		e := newReactEnv(t, 1)
		st := model.AgentFinished
		if err := e.st.UpdateAgentSession(t.Context(), e.session.ID, model.AgentSessionUpdate{State: &st}); err != nil {
			t.Fatal(err)
		}
		e.read(t, 1, failing("a", 11))
		if e.rr.count() != 0 || len(e.snd.got()) != 0 {
			t.Errorf("reruns %d, messages %+v", e.rr.count(), e.snd.got())
		}
	})
	t.Run("done task", func(t *testing.T) {
		e := newReactEnv(t, 1)
		id, _ := model.ParseDisplayID("MOD-1")
		done := "Done"
		if _, err := e.st.UpdateTask(t.Context(), "tester", id, model.UpdateTaskInput{Status: &done}); err != nil {
			t.Fatal(err)
		}
		e.read(t, 1, failing("a", 11))
		if e.rr.count() != 0 || len(e.snd.got()) != 0 {
			t.Errorf("reruns %d, messages %+v", e.rr.count(), e.snd.got())
		}
	})
}

func TestReactMergedRestartsSiblings(t *testing.T) {
	e := newReactEnv(t, 1, 2)
	e.expireWatches(t)
	if e.pr(t, 2).Watching {
		t.Fatal("sibling still watched before the merge")
	}
	merged := open()
	merged.State = model.PRStateMerged
	e.set(1, merged)
	e.w.Refresh(t.Context(), []model.PullRequest{*e.pr(t, 1)})
	// Refresh reacts in the background.
	eventually(t, "sibling watch restart", func() bool { return e.pr(t, 2).Watching })
}

func TestNoReactionsWhenDisabled(t *testing.T) {
	e := newReactEnv(t, 1)
	w := prwatch.New(t.Context(), e.st, e.f, time.Now)
	e.set(1, failing("a", 11))
	w.Tick(t.Context())
	if e.rr.count() != 0 || len(e.snd.got()) != 0 {
		t.Errorf("reruns %d, messages %+v", e.rr.count(), e.snd.got())
	}
	p := e.pr(t, 1)
	if p.Checks == nil || *p.Checks != model.PRChecksFailing || p.Reaction.RerunSHA != "" {
		t.Errorf("pr = %+v", p)
	}
}

func TestReactUnreachableSessionAsksOwner(t *testing.T) {
	e := newReactEnv(t, 1)
	e.snd.err = errors.New("host gone")
	// No failed runs to rerun: the first failing reading asks for a fix.
	e.read(t, 1, failing("a"))
	a, err := e.st.GetAgentSession(t.Context(), e.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Attention != model.AttentionCIFailing {
		t.Errorf("attention = %q", a.Attention)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	cs, err := e.st.ListComments(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := "milepost could not reach the agent session to ask it to fix CI on " + prURL(1) + ": host gone."
	if len(cs) != 1 || cs[0].Body != want {
		t.Errorf("comments = %+v", cs)
	}
	if r := e.pr(t, 1).Reaction; r.HoldUntil != nil {
		t.Errorf("hold = %v, want none", r.HoldUntil)
	}
}

func TestRefreshDoesNotWaitForReactions(t *testing.T) {
	e := newReactEnv(t, 1)
	e.snd.block = make(chan struct{})
	released := false
	release := func() {
		if !released {
			released = true
			close(e.snd.block)
		}
	}
	defer release()
	e.expireWatches(t)
	e.set(1, failing("a"))
	done := make(chan struct{})
	go func() {
		e.w.Refresh(t.Context(), []model.PullRequest{*e.pr(t, 1)})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Refresh waited for the blocked sender")
	}
	if c := e.pr(t, 1).Checks; c == nil || *c != model.PRChecksFailing {
		t.Errorf("checks after Refresh = %v, want failing recorded", c)
	}
	release()
	eventually(t, "fix request", func() bool { return len(e.snd.got()) == 1 })
	eventually(t, "reaction saved", func() bool { return e.pr(t, 1).Reaction.FixRequests == 1 })
}

func TestReactNoHoldWhenWatchingOff(t *testing.T) {
	e := newReactEnv(t, 1)
	if err := e.st.SetPRWatchMinutes(t.Context(), "tester", 0); err != nil {
		t.Fatal(err)
	}
	e.expireWatches(t)
	e.set(1, failing("a"))
	e.w.Refresh(t.Context(), []model.PullRequest{*e.pr(t, 1)})
	eventually(t, "fix request saved", func() bool { return e.pr(t, 1).Reaction.FixRequests == 1 })
	if len(e.snd.got()) != 1 {
		t.Errorf("messages = %+v", e.snd.got())
	}
	if r := e.pr(t, 1).Reaction; r.HoldUntil != nil {
		t.Errorf("hold = %v, want none while watching is off", r.HoldUntil)
	}
}

func TestOnMergedIsToldOnceAlsoWithoutReactions(t *testing.T) {
	st := openStore(t)
	linkPRs(t, st, 1)
	merged := open()
	merged.State = model.PRStateMerged
	f := &fakeChecker{results: map[string]result{prURL(1): {c: open()}}}
	now := time.Now()
	w := newWatcher(t, st, f, func() time.Time { return now })
	var told []string
	w.OnMerged(func(taskID string) { told = append(told, taskID) })
	w.Tick(t.Context())
	if len(told) != 0 {
		t.Fatalf("told %v about an open pull request", told)
	}
	f.results[prURL(1)] = result{c: merged}
	for range 2 {
		now = now.Add(time.Minute)
		w.Tick(t.Context())
	}
	if want := loadPRs(t, st)[1].TaskID; len(told) != 1 || told[0] != want {
		t.Errorf("told %v, want [%s]", told, want)
	}
}
