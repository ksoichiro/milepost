package autoresume

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// fakeStore keeps the due resumes in memory. TakeAgentResume removes the
// candidate, as the real one clears resume_at, and outcomes overrides it.
type fakeStore struct {
	mu       sync.Mutex
	settings model.AutoStartSettings
	working  int
	slots    map[string]model.RunnerSlots
	due      []model.AgentResumeCandidate
	outcomes map[string]store.ResumeOutcome
	comments []string
	takes    []string
	restored []string
	announce []string
}

func (f *fakeStore) RestoreAgentResume(_ context.Context, id string, at time.Time, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored = append(f.restored, fmt.Sprintf("%s@%d", id, at.Unix()))
	return nil
}

func (f *fakeStore) AgentRestartInput(context.Context, string) (model.AgentRestartInput, error) {
	return model.AgentRestartInput{Actor: "milepost-auto-start", Backend: "claude", Model: "opus", Effort: "high",
		PermissionMode: "auto", Prompt: "do it", Trigger: model.AgentTriggerSchedule, Runner: "attic"}, nil
}

func (f *fakeStore) AnnounceAgentResumed(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.announce = append(f.announce, id)
	return nil
}

func (f *fakeStore) AutoStartSettings(context.Context) (model.AutoStartSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings, nil
}

func (f *fakeStore) WorkingAgentSessions(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.working, nil
}

func (f *fakeStore) RunnerSlots(context.Context) (map[string]model.RunnerSlots, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]model.RunnerSlots{}
	maps.Copy(out, f.slots)
	return out, nil
}

func (f *fakeStore) DueAgentResumes(context.Context, time.Time) ([]model.AgentResumeCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.AgentResumeCandidate(nil), f.due...), nil
}

func (f *fakeStore) TakeAgentResume(_ context.Context, id string, _ time.Time, maxCount int) (store.ResumeOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takes = append(f.takes, fmt.Sprintf("%s/%d", id, maxCount))
	for i, c := range f.due {
		if c.SessionID == id {
			f.due = append(f.due[:i], f.due[i+1:]...)
			break
		}
	}
	if o, ok := f.outcomes[id]; ok {
		return o, nil
	}
	return store.ResumeSend, nil
}

func (f *fakeStore) AddComment(_ context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, fmt.Sprintf("%s %s: %s", actor, id, in.Body))
	return &model.Comment{}, nil
}

type fakeSender struct {
	st    *fakeStore
	fail  map[string]error
	mu    sync.Mutex
	calls []string
	// onSend runs before Send returns, to cancel the context mid-send.
	onSend func()
}

func (f *fakeSender) SendAutoResume(_ context.Context, id, text string, _ []string) error {
	f.mu.Lock()
	f.calls = append(f.calls, id+"|"+text)
	err := f.fail[id]
	f.mu.Unlock()
	if f.onSend != nil {
		f.onSend()
	}
	if err != nil {
		return err
	}
	f.st.mu.Lock()
	f.st.working++
	f.st.mu.Unlock()
	return nil
}

func (f *fakeSender) ids() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}

func newFixture(max int, sessions ...string) (*fakeStore, *fakeSender, *Resumer, *string) {
	st := &fakeStore{settings: model.AutoStartSettings{MaxWorking: max}, outcomes: map[string]store.ResumeOutcome{}}
	for i, id := range sessions {
		st.due = append(st.due, model.AgentResumeCandidate{
			SessionID: id, Task: model.DisplayID{Prefix: "FUD", Number: int64(i + 1)}})
	}
	snd := &fakeSender{st: st, fail: map[string]error{}}
	reason := ""
	r := New(st, snd, func() string { return reason }, func() time.Time { return time.Unix(1000, 0) })
	return st, snd, r, &reason
}

func want(t *testing.T, got []string, ids ...string) {
	t.Helper()
	exp := []string{}
	for _, id := range ids {
		exp = append(exp, id+"|"+Message)
	}
	if fmt.Sprint(got) != fmt.Sprint(exp) {
		t.Fatalf("sends = %v, want %v", got, exp)
	}
}

func TestTickResumesDueInOrderUpToMax(t *testing.T) {
	st, snd, r, _ := newFixture(2, "a", "b", "c")
	r.Tick(t.Context())
	want(t, snd.ids(), "a", "b")
	if len(st.due) != 1 || st.due[0].SessionID != "c" {
		t.Fatalf("due = %v, want only c left", st.due)
	}
	if st.takes[0] != "a/3" {
		t.Fatalf("takes = %v, want max count 3", st.takes)
	}
}

func TestTickWaitsForSlot(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	st.working = 1
	r.Tick(t.Context())
	want(t, snd.ids())
	st.mu.Lock()
	st.working = 0
	st.mu.Unlock()
	r.Tick(t.Context())
	want(t, snd.ids(), "a")
}

func TestTickIgnoresAutoStartEnabled(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	st.settings.Enabled = false
	r.Tick(t.Context())
	want(t, snd.ids(), "a")
}

func TestTickExhausted(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	st.outcomes["a"] = store.ResumeExhausted
	r.Tick(t.Context())
	want(t, snd.ids())
	exp := "milepost-auto-resume FUD-1: Auto resume stopped: the usage limit was hit 3 times in a row."
	if fmt.Sprint(st.comments) != fmt.Sprint([]string{exp}) {
		t.Fatalf("comments = %v, want %q", st.comments, exp)
	}
}

func TestTickSendError(t *testing.T) {
	st, snd, r, _ := newFixture(2, "a")
	snd.fail["a"] = errors.New("worktree gone")
	r.Tick(t.Context())
	r.Tick(t.Context())
	if len(snd.ids()) != 1 {
		t.Fatalf("sends = %v, want one and no retry", snd.ids())
	}
	exp := "milepost-auto-resume FUD-1: Auto resume failed: worktree gone"
	if fmt.Sprint(st.comments) != fmt.Sprint([]string{exp}) {
		t.Fatalf("comments = %v, want %q", st.comments, exp)
	}
}

// The owner finished the session after the claim: nothing is resumed, the owner
// is not told, and the resume is not put back.
func TestTickSessionFinishedAfterClaim(t *testing.T) {
	st, snd, r, _ := newFixture(2, "a")
	snd.fail["a"] = fmt.Errorf("send: %w", agent.ErrFinishedNotResumed)
	r.Tick(t.Context())
	r.Tick(t.Context())
	if len(snd.ids()) != 1 {
		t.Fatalf("sends = %v, want one and no retry", snd.ids())
	}
	if len(st.comments) != 0 {
		t.Fatalf("comments = %v, want none", st.comments)
	}
	if len(st.restored) != 0 {
		t.Fatalf("restored = %v, want none", st.restored)
	}
}

func TestTickUnavailable(t *testing.T) {
	st, snd, r, reason := newFixture(1, "a")
	*reason = "no token"
	r.Tick(t.Context())
	want(t, snd.ids())
	if len(st.takes) != 0 {
		t.Fatalf("takes = %v, want none", st.takes)
	}
}

func TestTickNilSenderIsNeverCalled(t *testing.T) {
	st := &fakeStore{settings: model.AutoStartSettings{MaxWorking: 1},
		due: []model.AgentResumeCandidate{{SessionID: "a"}}}
	r := New(st, nil, func() string { return "" }, time.Now)
	r.Tick(t.Context())
	if len(st.takes) != 0 {
		t.Fatalf("takes = %v, want none", st.takes)
	}
}

func TestTickGoneSkipped(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a", "b")
	st.outcomes["a"] = store.ResumeGone
	r.Tick(t.Context())
	want(t, snd.ids(), "b")
	if len(st.comments) != 0 {
		t.Fatalf("comments = %v, want none", st.comments)
	}
}

func TestTickAnnouncesOnlyDeliveredResumes(t *testing.T) {
	st, snd, r, _ := newFixture(3, "a", "b")
	snd.fail["a"] = errors.New("worktree gone")
	r.Tick(t.Context())
	if fmt.Sprint(st.announce) != "[b]" {
		t.Fatalf("announced = %v, want only b", st.announce)
	}
}

func TestTickShutdownRestoresResume(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	st.due[0].ResumeAt = time.Unix(500, 0)
	ctx, cancel := context.WithCancel(t.Context())
	snd.fail["a"] = context.Canceled
	snd.onSend = cancel
	r.Tick(ctx)
	if fmt.Sprint(st.restored) != "[a@500]" {
		t.Fatalf("restored = %v", st.restored)
	}
	if len(st.comments) != 0 || len(st.announce) != 0 {
		t.Fatalf("comments = %v, announced = %v, want none", st.comments, st.announce)
	}
}

// A send that failed for its own reason keeps the failure comment even when the
// server happened to be shutting down at the same moment.
func TestTickShutdownKeepsFailureComment(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	ctx, cancel := context.WithCancel(t.Context())
	snd.fail["a"] = errors.New("worktree gone")
	snd.onSend = cancel
	r.Tick(ctx)
	if len(st.restored) != 0 {
		t.Fatalf("restored = %v, want none", st.restored)
	}
	if len(st.comments) != 1 {
		t.Fatalf("comments = %v, want the failure comment", st.comments)
	}
}

func TestRunWaitsForTheStartDelay(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { r.Run(ctx, time.Hour, time.Hour); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	want(t, snd.ids())
	if len(st.takes) != 0 {
		t.Fatalf("takes = %v, want none before the delay", st.takes)
	}

	_, snd, r, _ = newFixture(1, "a")
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	go r.Run(ctx, 0, time.Hour)
	deadline := time.Now().Add(2 * time.Second)
	for len(snd.ids()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	want(t, snd.ids(), "a")
}

func TestTickSignInUsesItsOwnMessage(t *testing.T) {
	st, snd, r, _ := newFixture(2, "a", "b")
	st.due[0].Kind = model.ResumeKindSignIn
	r.Tick(t.Context())
	if got := fmt.Sprint(snd.ids()); got != fmt.Sprint([]string{"a|" + SignInMessage, "b|" + Message}) {
		t.Fatalf("sends = %v", got)
	}
}

func TestTickSignInExpired(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a")
	st.outcomes["a"] = store.ResumeExpired
	r.Tick(t.Context())
	want(t, snd.ids())
	exp := "milepost-auto-resume FUD-1: Auto resume stopped: the sign-in was not restored within 24 hours."
	if fmt.Sprint(st.comments) != fmt.Sprint([]string{exp}) {
		t.Fatalf("comments = %v, want %q", st.comments, exp)
	}
}

type fakeStarter struct {
	st    *fakeStore
	err   error
	calls []string
	// onStart runs before Start returns, to cancel the context mid-start.
	onStart func()
}

func (f *fakeStarter) Start(_ context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error) {
	f.calls = append(f.calls, fmt.Sprintf("%s %s %+v", actor, id, in))
	if f.onStart != nil {
		f.onStart()
	}
	if f.err != nil {
		return nil, f.err
	}
	return &model.AgentSession{ID: "new"}, nil
}

func restartFixture(err error) (*fakeStore, *fakeSender, *fakeStarter, *Resumer) {
	st, snd, r, _ := newFixture(2, "a")
	st.due[0].Kind, st.due[0].Restart = model.ResumeKindSignIn, true
	starter := &fakeStarter{st: st, err: err}
	r.SetStarter(starter)
	return st, snd, starter, r
}

func TestTickRestartsFailedStartInsteadOfSending(t *testing.T) {
	st, snd, starter, r := restartFixture(nil)
	r.Tick(t.Context())
	want(t, snd.ids())
	exp := "milepost-auto-start FUD-1 {Prompt:do it Model:opus Effort:high PermissionMode:auto Backend:claude ImageIDs:[] Trigger:schedule BaseBranch: ReleasedBy: Runner:attic WithinRunnerLimit:true}"
	if fmt.Sprint(starter.calls) != fmt.Sprint([]string{exp}) {
		t.Fatalf("starts = %v, want %q", starter.calls, exp)
	}
	if len(st.comments) != 1 || !strings.Contains(st.comments[0], "started agent session `new` again") {
		t.Fatalf("comments = %v", st.comments)
	}
}

func TestTickRestartStillSignedOutStaysQuiet(t *testing.T) {
	st, _, starter, r := restartFixture(fmt.Errorf("%w: Not logged in", agent.ErrStartFailed))
	r.Tick(t.Context())
	if len(starter.calls) != 1 || len(st.comments) != 0 {
		t.Fatalf("starts = %v, comments = %v, want one start and no comment", starter.calls, st.comments)
	}
}

func TestTickRestartOtherFailureIsCommented(t *testing.T) {
	st, _, _, r := restartFixture(errors.New("repository path is gone"))
	r.Tick(t.Context())
	exp := "milepost-auto-resume FUD-1: Auto resume failed: repository path is gone"
	if fmt.Sprint(st.comments) != fmt.Sprint([]string{exp}) {
		t.Fatalf("comments = %v, want %q", st.comments, exp)
	}
}

func TestTickRestartExpiredDoesNotStart(t *testing.T) {
	st, _, starter, r := restartFixture(nil)
	st.outcomes["a"] = store.ResumeExpired
	r.Tick(t.Context())
	if len(starter.calls) != 0 || len(st.comments) != 1 {
		t.Fatalf("starts = %v, comments = %v", starter.calls, st.comments)
	}
}

func TestTickRestartConflictStaysQuiet(t *testing.T) {
	st, _, _, r := restartFixture(fmt.Errorf("%w: task FUD-1 already has a live agent session", store.ErrConflict))
	r.Tick(t.Context())
	if len(st.comments) != 0 {
		t.Fatalf("comments = %v, want none", st.comments)
	}
}

func TestTickRestartCanceledRestoresWithoutComment(t *testing.T) {
	st, _, starter, r := restartFixture(fmt.Errorf("%w: start was canceled", agent.ErrStartFailed))
	ctx, cancel := context.WithCancel(t.Context())
	starter.onStart = cancel
	r.Tick(ctx)
	if len(st.comments) != 0 || len(st.restored) != 1 {
		t.Fatalf("comments = %v, restored = %v, want no comment and one restore", st.comments, st.restored)
	}
}

func TestTickWaitsForTheRunner(t *testing.T) {
	st, snd, r, _ := newFixture(1, "a", "b")
	away := map[string]bool{"a": true}
	r.SetPlace(func(_ context.Context, c model.AgentResumeCandidate) agent.StartPlace {
		if away[c.SessionID] {
			return agent.StartPlace{Remote: true, RunnerID: "studio", Away: "offline"}
		}
		return agent.StartPlace{Remote: true, RunnerID: "studio"}
	})
	r.Tick(t.Context())
	want(t, snd.ids(), "b")
	if len(st.due) != 1 || len(st.takes) != 1 {
		t.Fatalf("due = %v, takes = %v: the resume of a was taken", st.due, st.takes)
	}
	st.working, away["a"] = 0, false
	r.Tick(t.Context())
	want(t, snd.ids(), "b", "a")
}

func TestTickWaitsForASlotOnTheRunner(t *testing.T) {
	st, snd, r, _ := newFixture(5, "a", "b", "c")
	on := map[string]string{"a": "studio", "b": "air", "c": "air"}
	r.SetPlace(func(_ context.Context, c model.AgentResumeCandidate) agent.StartPlace {
		return agent.StartPlace{Remote: true, RunnerID: on[c.SessionID]}
	})
	st.slots = map[string]model.RunnerSlots{"studio": {Name: "studio", Working: 1, Max: 1}, "air": {Name: "air", Max: 1}}
	r.Tick(t.Context())
	// a does not hold up b, and b takes the slot c would need.
	want(t, snd.ids(), "b")
	if len(st.takes) != 1 || len(st.due) != 2 {
		t.Fatalf("takes = %v, due = %v", st.takes, st.due)
	}
	st.slots["studio"] = model.RunnerSlots{Name: "studio", Max: 1}
	st.slots["air"] = model.RunnerSlots{Name: "air", Working: 1, Max: 1}
	r.Tick(t.Context())
	want(t, snd.ids(), "b", "a")
}

func TestTickWaitsForASlotOnTheServer(t *testing.T) {
	st, snd, r, _ := newFixture(5, "a")
	st.slots = map[string]model.RunnerSlots{model.LocalRunnerID: {Name: "local", Working: 2, Max: 2}}
	r.Tick(t.Context())
	want(t, snd.ids())
}

func TestTickLeavesAResumeTheStoreFoundNoSlotFor(t *testing.T) {
	st, snd, r, _ := newFixture(5, "a")
	st.outcomes["a"] = store.ResumeFull
	r.Tick(t.Context())
	want(t, snd.ids())
	if len(st.comments) != 0 {
		t.Fatalf("comments = %v", st.comments)
	}
}

func TestTickRestartOnAFullRunnerIsPutBack(t *testing.T) {
	st, _, _, r := restartFixture(fmt.Errorf("%w: 1 of 1", store.ErrRunnerFull))
	r.Tick(t.Context())
	if len(st.comments) != 0 || len(st.restored) != 1 {
		t.Fatalf("comments = %v, restored = %v", st.comments, st.restored)
	}
}
