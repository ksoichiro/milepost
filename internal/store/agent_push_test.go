package store

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

type recorder struct {
	mu  sync.Mutex
	got []model.AgentAttention
}

func (r *recorder) add(a model.AgentAttention) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, a)
}

func (r *recorder) items() []model.AgentAttention {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]model.AgentAttention(nil), r.got...)
}

func notifierStore(t *testing.T) (*Store, *recorder, *model.AgentSession) {
	t.Helper()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "Fix the thing"})
	a := newSession(t, s, "MOD-1")
	r := &recorder{}
	s.SetAgentNotifier(r.add)
	return s, r, a
}

func TestNotifierWorkingToNeedsYou(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	mustAppend(t, s, a.ID, claudeEvent(1, "control_request/can_use_tool", `{"request":{"tool_name":"AskUserQuestion"}}`))
	got := r.items()
	if len(got) != 1 {
		t.Fatalf("notifications = %+v, want 1", got)
	}
	want := model.AgentAttention{SessionID: a.ID, DisplayID: "MOD-1", ProjectPrefix: "MOD",
		Title: "Fix the thing", Badge: "needs_you", Question: true, Kind: "task", StartedAt: a.CreatedAt}
	if got[0] != want {
		t.Errorf("got %+v, want %+v", got[0], want)
	}
}

func TestNotifierRunningToFailedByUpdate(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentRunning)
	if n := len(r.items()); n != 0 {
		t.Fatalf("starting to running notified %d times", n)
	}
	setState(t, s, a.ID, model.AgentFailed)
	got := r.items()
	if len(got) != 1 || got[0].Badge != "failed" || got[0].SessionID != a.ID {
		t.Errorf("notifications = %+v", got)
	}
}

func TestNotifierIdleToStoppedIsQuiet(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentIdle)
	if n := len(r.items()); n != 1 {
		t.Fatalf("idle notified %d times, want 1", n)
	}
	setState(t, s, a.ID, model.AgentStopped)
	if n := len(r.items()); n != 1 {
		t.Errorf("idle to stopped notified again: %d", n)
	}
}

func TestNotifierRepeatedBadgeIsQuiet(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	mustAppend(t, s, a.ID, claudeEvent(1, "control_request/can_use_tool", `{"request":{"tool_name":"Bash"}}`))
	mustAppend(t, s, a.ID, claudeEvent(2, "control_request/can_use_tool", `{"request":{"tool_name":"Bash"}}`))
	if n := len(r.items()); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
}

func TestNotifierFinishIsQuiet(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentIdle)
	before := len(r.items())
	setState(t, s, a.ID, model.AgentFinished)
	if n := len(r.items()); n != before {
		t.Errorf("finish notified: %+v", r.items())
	}
}

func TestNotifierNewSessionAfterFinishedIsQuiet(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentFinished)
	b := newSession(t, s, "MOD-1")
	setState(t, s, b.ID, model.AgentRunning)
	if n := len(r.items()); n != 0 {
		t.Errorf("notifications = %+v, want none", r.items())
	}
}

func TestNotifierNotCalledOnFailedTransaction(t *testing.T) {
	t.Parallel()
	s, r, _ := notifierStore(t)
	st := model.AgentFailed
	if err := s.UpdateAgentSession(t.Context(), "nope", model.AgentSessionUpdate{State: &st}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if _, err := s.AppendAgentEvents(t.Context(), "nope", []model.AgentEvent{claudeEvent(1, "assistant", `{}`)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if n := len(r.items()); n != 0 {
		t.Errorf("notifications = %+v", r.items())
	}
}

func TestNotifierRunsAfterCommit(t *testing.T) {
	t.Parallel()
	s, _, a := notifierStore(t)
	var seen model.AgentState
	s.SetAgentNotifier(func(n model.AgentAttention) {
		got, err := s.GetAgentSession(t.Context(), n.SessionID)
		if err != nil {
			t.Error(err)
			return
		}
		seen = got.State
		// Reading from the callback must not deadlock.
		if _, err := s.AgentAttention(t.Context()); err != nil {
			t.Error(err)
		}
	})
	setState(t, s, a.ID, model.AgentFailed)
	if seen != model.AgentFailed {
		t.Errorf("callback saw %q, want failed", seen)
	}
}

func TestNotifierNeedsYouToYourTurn(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	mustAppend(t, s, a.ID, claudeEvent(1, "control_request/can_use_tool", `{"request":{"tool_name":"Bash"}}`))
	setState(t, s, a.ID, model.AgentIdle)
	got := r.items()
	if len(got) != 2 || got[0].Badge != "needs_you" || got[1].Badge != "your_turn" {
		t.Errorf("notifications = %+v", got)
	}
}

func TestNotifierYourTurnToFailed(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentIdle)
	setState(t, s, a.ID, model.AgentFailed)
	got := r.items()
	if len(got) != 2 || got[0].Badge != "your_turn" || got[1].Badge != "failed" {
		t.Errorf("notifications = %+v", got)
	}
}

func TestNotifierYourTurnByResultEvent(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentRunning)
	mustAppend(t, s, a.ID, claudeEvent(1, "result", `{"type":"result"}`))
	got := r.items()
	if len(got) != 1 || got[0].Badge != "your_turn" || got[0].SessionID != a.ID {
		t.Errorf("notifications = %+v", got)
	}
}

func TestNotifierFirstBadgeOfATaskWithNoEarlierSession(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	// The fixture session is the task's first, so before is nil.
	setState(t, s, a.ID, model.AgentFailed)
	if got := r.items(); len(got) != 1 || got[0].Badge != "failed" {
		t.Errorf("notifications = %+v", got)
	}
}

// An older failed session stays next to a newer one. Finishing the newer one
// makes the older one the badge again, which must not read as news.
func TestNotifierFinishingNewerSessionDoesNotSurfaceOlder(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentFailed)
	before := len(r.items())
	b := newSession(t, s, "MOD-1")
	setState(t, s, b.ID, model.AgentFinished)
	if n := len(r.items()); n != before {
		t.Errorf("finishing B notified: %+v", r.items()[before:])
	}
}

func TestPushDueResumeAt(t *testing.T) {
	t.Parallel()
	t1 := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	turn := func(at *time.Time) *model.AgentAttention {
		return &model.AgentAttention{SessionID: "s", Badge: "your_turn", ResumeAt: at}
	}
	tests := []struct {
		name          string
		before, after *model.AgentAttention
		want          bool
	}{
		{"time becomes known", turn(nil), turn(&t1), true},
		{"same time", turn(&t1), turn(&t1), false},
		{"another time", turn(&t1), turn(&t2), true},
		{"time cleared", turn(&t1), turn(nil), false},
	}
	for _, tt := range tests {
		if got := pushDue(tt.before, tt.after); got != tt.want {
			t.Errorf("%s: pushDue = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNotifierLimitPushesOnceWithResumeAt(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentRunning)
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	mustAppend(t, s, a.ID,
		rateEvent(1, "rejected", float64(reset.Unix())),
		claudeEvent(2, "result", `{"type":"result","is_error":true,"result":"Claude usage limit reached"}`))
	got := r.items()
	if len(got) != 1 || got[0].Badge != "your_turn" || got[0].ResumeAt == nil {
		t.Fatalf("notifications = %+v, want one your_turn with ResumeAt", got)
	}
	nearTime(t, got[0].ResumeAt, reset.Add(AgentResumeMargin), time.Second)
}

func TestNotifierLimitWithAutoResumeOffIsPlain(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	setState(t, s, a.ID, model.AgentRunning)
	mustAppend(t, s, a.ID,
		rateEvent(1, "rejected", float64(time.Now().Add(time.Hour).Unix())),
		claudeEvent(2, "result", `{"type":"result","is_error":true,"result":"Claude usage limit reached"}`))
	got := r.items()
	if len(got) != 1 || got[0].Badge != "your_turn" || got[0].ResumeAt != nil {
		t.Errorf("notifications = %+v, want one plain your_turn", got)
	}
}

func TestNotifierResumeTimeOnOtherBadgesStaysQuiet(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentFailed)
	n := len(r.items())
	mustAppend(t, s, a.ID, rateEvent(1, "rejected", float64(time.Now().Add(time.Hour).Unix())))
	if got := r.items()[n:]; len(got) != 0 {
		t.Errorf("resume time on a failed session pushed %+v", got)
	}
}

func TestNotifierTakeAgentResume(t *testing.T) {
	t.Parallel()
	s, r, a := notifierStore(t)
	now := time.Now()
	setState(t, s, a.ID, model.AgentIdle)
	putResume(t, s, a.ID, now.Add(-time.Minute), 0)
	before := len(r.items())
	if out, err := s.TakeAgentResume(t.Context(), a.ID, now, 3); err != nil || out != ResumeSend {
		t.Fatalf("take = %v, %v", out, err)
	}
	if got := r.items()[before:]; len(got) != 0 {
		t.Fatalf("take pushed %+v, want nothing before the message is delivered", got)
	}
	if err := s.AnnounceAgentResumed(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	got := r.items()[before:]
	if len(got) != 1 || !got[0].Resumed || got[0].SessionID != a.ID {
		t.Fatalf("notifications = %+v, want one Resumed", got)
	}

	// Nothing pending: no push.
	if out, _ := s.TakeAgentResume(t.Context(), a.ID, now, 3); out != ResumeGone {
		t.Fatalf("second take = %v", out)
	}
	setState(t, s, a.ID, model.AgentFinished)
	b := newSession(t, s, "MOD-1")
	setState(t, s, b.ID, model.AgentStopped)
	putResume(t, s, b.ID, now.Add(-time.Minute), 3)
	n := len(r.items())
	if out, _ := s.TakeAgentResume(t.Context(), b.ID, now, 3); out != ResumeExhausted {
		t.Fatalf("exhausted take = %v", out)
	}
	if len(r.items()) != n {
		t.Errorf("gone or exhausted pushed: %+v", r.items()[n:])
	}
}

func TestPushDueChat(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	chat := func(badge string, resume *time.Time) *model.AgentAttention {
		return &model.AgentAttention{SessionID: "c", Kind: "chat", Badge: badge, ResumeAt: resume}
	}
	tests := []struct {
		name  string
		after *model.AgentAttention
		want  bool
	}{
		{"needs you", chat("needs_you", nil), true},
		{"failed", chat("failed", nil), true},
		{"your turn", chat("your_turn", nil), true},
		{"limit with resume time", chat("your_turn", &at), false},
		{"working", chat("working", nil), false},
	}
	for _, tt := range tests {
		if got := pushDue(nil, tt.after); got != tt.want {
			t.Errorf("%s: pushDue = %v, want %v", tt.name, got, tt.want)
		}
	}
}
