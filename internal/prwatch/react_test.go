package prwatch_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/prwatch"
	"github.com/ksoichiro/fuda/internal/store"
)

type sent struct{ session, text string }

type fakeSender struct {
	mu   sync.Mutex
	msgs []sent
}

func (f *fakeSender) Send(_ context.Context, sessionID, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, sent{sessionID, text})
	return nil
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
		ClaudeSessionID: "11111111-1111-1111-1111-111111111111", Branch: "fuda/mod-1"})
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

func (e *reactEnv) read(t *testing.T, n int, c model.PRCheck) {
	t.Helper()
	e.f.mu.Lock()
	e.f.results[prURL(n)] = result{c: c}
	e.f.mu.Unlock()
	e.w.Tick(t.Context())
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
		!strings.HasPrefix(got[0].text, "fuda: CI is failing on "+prURL(1)) {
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
	if len(got) != 1 || got[0].text != "fuda: CI passed on "+prURL(1)+". No action is needed unless something is left to do." {
		t.Fatalf("messages = %+v", got)
	}
}

func TestReactConflictResolvesAndEscalates(t *testing.T) {
	e := newReactEnv(t, 1)
	conflict := model.PRCheck{State: model.PRStateOpen, Checks: model.PRChecksPassing, Mergeable: model.PRConflicting,
		HeadSHA: "a", BaseRef: "main"}
	e.read(t, 1, conflict)
	got := e.snd.got()
	want := "fuda: " + prURL(1) + " conflicts with its base branch. Fetch and merge origin/main (do not rebase), resolve the conflicts, run the tests, commit and push."
	if len(got) != 1 || got[0].text != want {
		t.Fatalf("messages = %+v", got)
	}
	if r := e.pr(t, 1).Reaction; r.HoldUntil == nil || r.ResolveRequestedAt == nil {
		t.Fatalf("reaction = %+v", r)
	}
	if _, err := e.st.AppendAgentEvents(t.Context(), e.session.ID, []model.AgentEvent{
		{Seq: 1, Source: "claude", Type: "result/success", Payload: []byte(`{"type":"result"}`)}}); err != nil {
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
	wantC := "fuda stopped asking the agent to resolve the conflict on " + prURL(1) + "."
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
	if _, err := e.st.DB().Exec(`UPDATE pull_requests SET watch_until = ?`,
		time.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000000000Z07:00")); err != nil {
		t.Fatal(err)
	}
	if e.pr(t, 2).Watching {
		t.Fatal("sibling still watched before the merge")
	}
	merged := open()
	merged.State = model.PRStateMerged
	e.f.results[prURL(1)] = result{c: merged}
	e.w.Refresh(t.Context(), []model.PullRequest{*e.pr(t, 1)})
	if !e.pr(t, 2).Watching {
		t.Error("sibling watch not restarted")
	}
}

func TestNoReactionsWhenDisabled(t *testing.T) {
	e := newReactEnv(t, 1)
	w := prwatch.New(t.Context(), e.st, e.f, time.Now)
	e.f.results[prURL(1)] = result{c: failing("a", 11)}
	w.Tick(t.Context())
	if e.rr.count() != 0 || len(e.snd.got()) != 0 {
		t.Errorf("reruns %d, messages %+v", e.rr.count(), e.snd.got())
	}
	p := e.pr(t, 1)
	if p.Checks == nil || *p.Checks != model.PRChecksFailing || p.Reaction.RerunSHA != "" {
		t.Errorf("pr = %+v", p)
	}
}
