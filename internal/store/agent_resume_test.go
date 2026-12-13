package store

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestParseLimitReset(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 1, 13, 0, 0, 0, time.FixedZone("JST", 9*3600))
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		text string
		want time.Time
		ok   bool
	}{
		{"pm", "Claude usage limit reached|resets at 3pm (Asia/Tokyo)", time.Date(2026, 11, 1, 15, 0, 0, 0, tokyo), true},
		{"minutes", "Claude usage limit reached|resets at 3:30pm (Asia/Tokyo)", time.Date(2026, 11, 1, 15, 30, 0, 0, tokyo), true},
		{"24 hour", "Claude usage limit reached|resets at 15:00 (Asia/Tokyo)", time.Date(2026, 11, 1, 15, 0, 0, 0, tokyo), true},
		{"next day", "Claude usage limit reached|resets at 11am (Asia/Tokyo)", time.Date(2026, 11, 2, 11, 0, 0, 0, tokyo), true},
		// Daylight saving time ends that morning, so the offset on the reset
		// date (-05:00) differs from the one at "at" (-04:00).
		{"dst zone", "Claude usage limit reached|resets at 3pm (America/New_York)", time.Date(2026, 11, 1, 15, 0, 0, 0, ny), true},
		{"unknown zone", "Claude usage limit reached|resets at 3pm (Mars/Base)", time.Time{}, false},
		{"no time", "usage limit reached", time.Time{}, false},
		{"noon word", "Claude usage limit reached|resets at noon (Asia/Tokyo)", time.Time{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseLimitReset(tt.text, at)
			if ok != tt.ok || (ok && !got.Equal(tt.want)) {
				t.Fatalf("got %v, %v want %v, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
	got, _ := parseLimitReset("resets at 3pm (America/New_York)", at)
	if _, off := got.Zone(); off != -5*3600 {
		t.Fatalf("offset = %d, want -18000", off)
	}
}

func rateEvent(seq int64, status string, resetsAt float64) model.AgentEvent {
	return claudeEvent(seq, "rate_limit_event", fmt.Sprintf(
		`{"type":"rate_limit_event","rate_limit_info":{"status":%q,"resetsAt":%v,"rateLimitType":"five_hour"}}`, status, resetsAt))
}

func limitResult(seq int64, at time.Time, text string) model.AgentEvent {
	ev := claudeEvent(seq, "result/success", fmt.Sprintf(`{"type":"result","subtype":"success","is_error":true,"result":%q}`, text))
	ev.CreatedAt = at
	return ev
}

func okResult(seq int64) model.AgentEvent {
	return claudeEvent(seq, "result/success", `{"type":"result","subtype":"success","is_error":false,"result":"done"}`)
}

func ownerEvent(seq int64, typ string) model.AgentEvent {
	return model.AgentEvent{Seq: seq, Source: "owner", Type: typ, Payload: []byte(`{}`)}
}

func nearTime(t *testing.T, got *time.Time, want time.Time, tol time.Duration) {
	t.Helper()
	if got == nil {
		t.Fatalf("resume_at = nil, want %v", want)
	}
	if d := got.Sub(want); d < -tol || d > tol {
		t.Fatalf("resume_at = %v, want %v", got, want)
	}
}

func TestAppendRejectedRateLimitSetsResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	mustAppend(t, s, a.ID, rateEvent(1, "rejected", float64(reset.Unix())))
	nearTime(t, sessionState(t, s, a.ID).ResumeAt, reset.Add(AgentResumeMargin), time.Second)

	// The fixture's reset time is long past: now plus the margin.
	b := nextSession(t, s)
	raw, err := os.ReadFile("../agent/stream/testdata/rate_limit_rejected.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, b.ID, claudeEvent(1, "rate_limit_event", string(raw)))
	nearTime(t, sessionState(t, s, b.ID).ResumeAt, time.Now().Add(AgentResumeMargin), 2*time.Second)
}

func TestAppendLimitResultSetsResumeWhenUnset(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	text := "Claude usage limit reached|resets at 3pm (Asia/Tokyo)"
	at := time.Date(2026, 11, 1, 13, 0, 0, 0, time.FixedZone("JST", 9*3600))
	mustAppend(t, s, a.ID, limitResult(1, at, text))
	want := time.Date(2026, 11, 1, 15, 0, 0, 0, time.FixedZone("JST", 9*3600)).Add(AgentResumeMargin)
	if got := sessionState(t, s, a.ID).ResumeAt; got == nil || !got.Equal(want) {
		t.Fatalf("resume_at = %v, want %v", got, want)
	}

	// An existing resume time wins over the text.
	b := nextSession(t, s)
	reset := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	mustAppend(t, s, b.ID, rateEvent(1, "rejected", float64(reset.Unix())), limitResult(2, at, text))
	nearTime(t, sessionState(t, s, b.ID).ResumeAt, reset.Add(AgentResumeMargin), time.Second)

	c := nextSession(t, s)
	mustAppend(t, s, c.ID, limitResult(1, at, "Claude usage limit reached"))
	if got := sessionState(t, s, c.ID).ResumeAt; got != nil {
		t.Fatalf("unparsable text set %v", got)
	}
}

func TestAppendClearsResume(t *testing.T) {
	t.Parallel()
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	tests := []struct {
		name  string
		ev    model.AgentEvent
		clear bool
	}{
		{"owner user", ownerEvent(2, "user"), true},
		{"owner control_response", ownerEvent(2, "control_response"), true},
		{"successful result", okResult(2), true},
		{"host exit while idle", hostExit(2, `{}`), false},
		{"host exit while running", hostExit(2, `{"message":"boom"}`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStore(t)
			a := nextSession(t, s)
			evs := []model.AgentEvent{rateEvent(1, "rejected", float64(reset.Unix()))}
			if tt.name == "host exit while idle" {
				evs = append(evs, stateEvent(10, "idle"))
			}
			if tt.name == "host exit while running" {
				evs = append(evs, stateEvent(10, "running"))
			}
			mustAppend(t, s, a.ID, evs...)
			mustAppend(t, s, a.ID, tt.ev)
			got := sessionState(t, s, a.ID)
			if tt.clear == (got.ResumeAt != nil) {
				t.Fatalf("resume_at = %v, clear = %v", got.ResumeAt, tt.clear)
			}
		})
	}
}

func TestAppendResentEventDoesNotReviveResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	rej := rateEvent(5, "rejected", float64(time.Now().Add(time.Hour).Unix()))
	mustAppend(t, s, a.ID, rej)
	mustAppend(t, s, a.ID, ownerEvent(6, "user"))
	mustAppend(t, s, a.ID, rej)
	if got := sessionState(t, s, a.ID).ResumeAt; got != nil {
		t.Fatalf("resent event revived %v", got)
	}
}

func TestResumeCountResets(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	count := func() int {
		var n int
		if err := s.db.QueryRowContext(t.Context(), `SELECT resume_count FROM agent_sessions WHERE id = ?`, a.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := s.db.ExecContext(t.Context(), `UPDATE agent_sessions SET resume_count = 2 WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, a.ID, ownerEvent(1, "user"))
	if n := count(); n != 2 {
		t.Fatalf("owner message changed count to %d", n)
	}
	mustAppend(t, s, a.ID, okResult(2))
	if n := count(); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
}

func TestFinishedClearsResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	mustAppend(t, s, a.ID, rateEvent(1, "rejected", float64(time.Now().Add(time.Hour).Unix())))
	if sessionState(t, s, a.ID).ResumeAt == nil {
		t.Fatal("resume not set")
	}
	setState(t, s, a.ID, model.AgentFinished)
	if got := sessionState(t, s, a.ID).ResumeAt; got != nil {
		t.Fatalf("finished kept %v", got)
	}
}

func TestAutoResumeOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	reset := float64(time.Now().Add(time.Hour).Unix())
	mustAppend(t, s, a.ID, rateEvent(1, "rejected", reset))
	var raw string
	if err := s.db.QueryRowContext(t.Context(), `SELECT resume_at FROM agent_sessions WHERE id = ?`, a.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != "" {
		t.Fatalf("recorded %q while off", raw)
	}

	// A resume stored before turning off is hidden, then back.
	if err := s.SetAgentAutoResume(t.Context(), "owner", true); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, a.ID, rateEvent(2, "rejected", reset))
	if sessionState(t, s, a.ID).ResumeAt == nil {
		t.Fatal("resume not set while on")
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	if got := sessionState(t, s, a.ID).ResumeAt; got != nil {
		t.Fatalf("shown while off: %v", got)
	}
	if list, err := s.ListAgentSessions(t.Context(), *a.TaskID); err != nil || list[0].ResumeAt != nil {
		t.Fatalf("list shows resume while off: %v %v", list, err)
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", true); err != nil {
		t.Fatal(err)
	}
	if sessionState(t, s, a.ID).ResumeAt == nil {
		t.Fatal("resume not back after turning on")
	}
}

func TestAgentAutoResumeSetting(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	stored, eff, err := s.AgentAutoResume(t.Context())
	if err != nil || stored != nil || !eff {
		t.Fatalf("unset: %v %v %v", stored, eff, err)
	}
	if err := s.SetAgentAutoResumeDefault(false); err != nil {
		t.Fatal(err)
	}
	stored, eff, err = s.AgentAutoResume(t.Context())
	if err != nil || stored != nil || eff {
		t.Fatalf("default false: %v %v %v", stored, eff, err)
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", true); err != nil {
		t.Fatal(err)
	}
	stored, eff, err = s.AgentAutoResume(t.Context())
	if err != nil || stored == nil || !*stored || !eff {
		t.Fatalf("stored true: %v %v %v", stored, eff, err)
	}
}

// nextSession creates a task in a shared test project and a session on it.
func nextSession(t *testing.T, s *Store) *model.AgentSession {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		mustProject(t, s, "MOD")
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	return newSession(t, s, fmt.Sprintf("MOD-%d", n+1))
}

func TestTaskDetailHidesResumeWhileOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	mustAppend(t, s, a.ID, rateEvent(1, "rejected", float64(time.Now().Add(time.Hour).Unix())))
	detailResume := func() *time.Time {
		d, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
		if err != nil || len(d.AgentSessions) != 1 {
			t.Fatalf("detail: %v %v", d, err)
		}
		return d.AgentSessions[0].ResumeAt
	}
	live := func() *time.Time {
		l, err := s.LiveAgentSessions(t.Context())
		if err != nil || len(l) != 1 {
			t.Fatalf("live: %v %v", l, err)
		}
		return l[0].ResumeAt
	}
	if detailResume() == nil || live() == nil {
		t.Fatal("resume missing while on")
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	if detailResume() != nil || live() != nil {
		t.Fatal("resume shown while off")
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", true); err != nil {
		t.Fatal(err)
	}
	if detailResume() == nil || live() == nil {
		t.Fatal("resume missing after turning on")
	}
}

// putResume stores a resume time and count directly, bypassing the event
// rules, so a test can pick the session state independently.
func putResume(t *testing.T, s *Store, id string, at time.Time, count int) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), `UPDATE agent_sessions SET resume_at = ?, resume_count = ? WHERE id = ?`,
		formatTime(at), count, id); err != nil {
		t.Fatal(err)
	}
}

func rawResume(t *testing.T, s *Store, id string) (string, int) {
	t.Helper()
	var raw string
	var n int
	if err := s.db.QueryRowContext(t.Context(), `SELECT resume_at, resume_count FROM agent_sessions WHERE id = ?`, id).Scan(&raw, &n); err != nil {
		t.Fatal(err)
	}
	return raw, n
}

func TestDueAgentResumesOrder(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mk := func(prio string) *model.AgentSession {
		in := model.CreateTaskInput{Title: "x"}
		if prio != "" {
			in.Priority = ptr(prio)
		}
		task := mustTask(t, s, "MOD", in)
		a := newSession(t, s, task.DisplayID)
		setState(t, s, a.ID, model.AgentIdle)
		return a
	}
	now := time.Now()
	p2, p0, none, p0late, future := mk("P2"), mk("P0"), mk(""), mk("P0"), mk("P0")
	for _, a := range []*model.AgentSession{p2, p0, none, p0late} {
		putResume(t, s, a.ID, now.Add(-time.Minute), 0)
	}
	putResume(t, s, future.ID, now.Add(time.Hour), 0)
	ids := func() []string {
		t.Helper()
		got, err := s.DueAgentResumes(t.Context(), now)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, c := range got {
			out = append(out, c.Task.String())
		}
		return out
	}
	if got, want := fmt.Sprint(ids()), fmt.Sprint([]string{"MOD-2", "MOD-4", "MOD-1", "MOD-3"}); got != want {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 0 {
		t.Fatalf("off: %v", got)
	}
}

func TestTakeAgentResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	now := time.Now()
	take := func(a *model.AgentSession, max int) ResumeOutcome {
		t.Helper()
		out, err := s.TakeAgentResume(t.Context(), a.ID, now, max)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	idle := nextSession(t, s)
	setState(t, s, idle.ID, model.AgentIdle)
	putResume(t, s, idle.ID, now.Add(-time.Minute), 0)
	if got := take(idle, 3); got != ResumeSend {
		t.Fatalf("idle due = %v", got)
	}
	if raw, n := rawResume(t, s, idle.ID); raw != "" || n != 1 {
		t.Fatalf("after send: %q %d", raw, n)
	}
	if got := take(idle, 3); got != ResumeGone {
		t.Fatalf("second call = %v", got)
	}

	early := nextSession(t, s)
	setState(t, s, early.ID, model.AgentIdle)
	putResume(t, s, early.ID, now.Add(time.Hour), 1)
	before, _ := rawResume(t, s, early.ID)
	if got := take(early, 3); got != ResumeGone {
		t.Fatalf("not due = %v", got)
	}
	if raw, n := rawResume(t, s, early.ID); raw != before || n != 1 {
		t.Fatalf("not due changed: %q %d", raw, n)
	}

	running := nextSession(t, s)
	setState(t, s, running.ID, model.AgentRunning)
	putResume(t, s, running.ID, now.Add(-time.Minute), 0)
	if got := take(running, 3); got != ResumeGone {
		t.Fatalf("running = %v", got)
	}
	if raw, n := rawResume(t, s, running.ID); raw != "" || n != 0 {
		t.Fatalf("running: %q %d", raw, n)
	}

	spent := nextSession(t, s)
	setState(t, s, spent.ID, model.AgentStopped)
	putResume(t, s, spent.ID, now.Add(-time.Minute), 3)
	if got := take(spent, 3); got != ResumeExhausted {
		t.Fatalf("exhausted = %v", got)
	}
	if raw, n := rawResume(t, s, spent.ID); raw != "" || n != 0 {
		t.Fatalf("exhausted: %q %d, want the count reset", raw, n)
	}
}

func TestTakeAgentResumeGoneWhenNotNewest(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	now := time.Now()
	old := nextSession(t, s)
	setState(t, s, old.ID, model.AgentStopped)
	// A stale resume left behind (set directly, as CreateAgentSession clears it).
	newer := newSession(t, s, "MOD-1")
	putResume(t, s, old.ID, now.Add(-time.Minute), 1)
	out, err := s.TakeAgentResume(t.Context(), old.ID, now, 3)
	if err != nil || out != ResumeGone {
		t.Fatalf("older session = %v, %v", out, err)
	}
	if raw, _ := rawResume(t, s, old.ID); raw != "" {
		t.Fatalf("resume_at = %q, want cleared", raw)
	}
	// A finished newer session does not count.
	setState(t, s, newer.ID, model.AgentFinished)
	putResume(t, s, old.ID, now.Add(-time.Minute), 1)
	if out, _ := s.TakeAgentResume(t.Context(), old.ID, now, 3); out != ResumeSend {
		t.Fatalf("newest non-finished = %v, want send", out)
	}
}

func TestCreateAgentSessionClearsOthersResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	old := nextSession(t, s)
	setState(t, s, old.ID, model.AgentStopped)
	putResume(t, s, old.ID, time.Now().Add(time.Hour), 2)
	newSession(t, s, "MOD-1")
	if raw, n := rawResume(t, s, old.ID); raw != "" || n != 0 {
		t.Fatalf("old session: %q %d, want cleared", raw, n)
	}
}

func TestRestoreAgentResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	setState(t, s, a.ID, model.AgentIdle)
	now := time.Now().Truncate(time.Second)
	putResume(t, s, a.ID, now.Add(-time.Minute), 1)
	if out, _ := s.TakeAgentResume(t.Context(), a.ID, now, 3); out != ResumeSend {
		t.Fatalf("take = %v", out)
	}
	if err := s.RestoreAgentResume(t.Context(), a.ID, now.Add(-time.Minute), model.ResumeKindUsageLimit); err != nil {
		t.Fatal(err)
	}
	if raw, n := rawResume(t, s, a.ID); raw != formatTime(now.Add(-time.Minute)) || n != 1 {
		t.Fatalf("restored: %q %d", raw, n)
	}
	putResume(t, s, a.ID, time.Time{}, 0)
	if err := s.RestoreAgentResume(t.Context(), a.ID, now, model.ResumeKindUsageLimit); err != nil {
		t.Fatal(err)
	}
	if _, n := rawResume(t, s, a.ID); n != 0 {
		t.Fatalf("count = %d, want it not below 0", n)
	}
}

// A resume the owner took over while the message was in flight must stay gone.
func TestRestoreAgentResumeKeepsOwnerChanges(t *testing.T) {
	t.Parallel()
	now := time.Now().Truncate(time.Second)
	at := now.Add(-time.Minute)
	for name, takeover := range map[string]func(*testing.T, *Store, string){
		"clear": func(t *testing.T, s *Store, id string) {
			if err := s.ClearAgentResume(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		},
		"owner message": func(t *testing.T, s *Store, id string) {
			// An owner message leaves the count alone but moves the state on.
			setState(t, s, id, model.AgentRunning)
			putResume(t, s, id, time.Time{}, 1)
		},
		"new limit hit": func(t *testing.T, s *Store, id string) {
			putResume(t, s, id, now.Add(time.Hour), 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			a := nextSession(t, s)
			setState(t, s, a.ID, model.AgentIdle)
			putResume(t, s, a.ID, at, 1)
			if out, _ := s.TakeAgentResume(t.Context(), a.ID, now, 3); out != ResumeSend {
				t.Fatalf("take = %v", out)
			}
			takeover(t, s, a.ID)
			wantRaw, wantN := rawResume(t, s, a.ID)
			if err := s.RestoreAgentResume(t.Context(), a.ID, at, model.ResumeKindUsageLimit); err != nil {
				t.Fatal(err)
			}
			if raw, n := rawResume(t, s, a.ID); raw != wantRaw || n != wantN {
				t.Fatalf("after restore: %q %d, want %q %d", raw, n, wantRaw, wantN)
			}
		})
	}
}

func TestClearAgentResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	putResume(t, s, a.ID, time.Now().Add(time.Hour), 2)
	if err := s.ClearAgentResume(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if raw, n := rawResume(t, s, a.ID); raw != "" || n != 0 {
		t.Fatalf("after clear: %q %d", raw, n)
	}
	if err := s.ClearAgentResume(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}
}

func TestAttentionAndTaskListResumeAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	setState(t, s, a.ID, model.AgentIdle)
	at := time.Now().Add(time.Hour).Truncate(time.Second)
	putResume(t, s, a.ID, at, 0)
	check := func(wantSet bool) {
		t.Helper()
		items, err := s.AgentAttention(t.Context())
		if err != nil || len(items) != 1 {
			t.Fatalf("attention: %v %v", items, err)
		}
		page, err := s.ListTasks(t.Context(), model.ListOptions{})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("list: %v %v", page, err)
		}
		for name, got := range map[string]*time.Time{"attention": items[0].ResumeAt, "list": page.Items[0].AgentResumeAt} {
			if wantSet != (got != nil) || (wantSet && !got.Equal(at)) {
				t.Fatalf("%s resume_at = %v, want set=%v", name, got, wantSet)
			}
		}
	}
	check(true)
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestTaskReadsHideResumeWhileOff(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	parent := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "parent"})
	child := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "child", Parent: ptr(parent.DisplayID)})
	a := newSession(t, s, child.DisplayID)
	setState(t, s, a.ID, model.AgentIdle)
	putResume(t, s, a.ID, time.Now().Add(time.Hour), 0)
	// The parent has a session of its own so that its own field is set too.
	b := newSession(t, s, parent.DisplayID)
	setState(t, s, b.ID, model.AgentIdle)
	putResume(t, s, b.ID, time.Now().Add(time.Hour), 0)

	reads := func() map[string]*time.Time {
		t.Helper()
		pd, err := s.GetTask(t.Context(), mustDisplayID(t, parent.DisplayID))
		if err != nil || len(pd.Children) != 1 {
			t.Fatalf("parent detail: %v %v", pd, err)
		}
		cd, err := s.GetTask(t.Context(), mustDisplayID(t, child.DisplayID))
		if err != nil || cd.Parent == nil {
			t.Fatalf("child detail: %v %v", cd, err)
		}
		up, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, child.DisplayID), model.UpdateTaskInput{Title: ptr("child2")})
		if err != nil {
			t.Fatal(err)
		}
		return map[string]*time.Time{"parent self": pd.AgentResumeAt, "child via parent": pd.Children[0].AgentResumeAt,
			"parent via child": cd.Parent.AgentResumeAt, "update response": up.AgentResumeAt}
	}
	for name, got := range reads() {
		if got == nil {
			t.Fatalf("%s null while on", name)
		}
	}
	if err := s.SetAgentAutoResume(t.Context(), "owner", false); err != nil {
		t.Fatal(err)
	}
	for name, got := range reads() {
		if got != nil {
			t.Fatalf("%s = %v while off", name, got)
		}
	}
}

// The store does not care which CLI wrote the events: the Codex translator
// emits the same rate_limit_event, so a rejected one sets the resume time, and
// the text of a Codex limit error, which names no reset time, sets none.
func TestAppendCodexRateLimitSetsResumeOnlyWithResetTime(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		Backend: model.AgentBackendCodex, WorktreePath: "/tmp/wt", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	mustAppend(t, s, a.ID, limitResult(1, at, "You've hit your usage limit. Try again later."))
	if got := sessionState(t, s, a.ID).ResumeAt; got != nil {
		t.Fatalf("limit text without a reset time set %v", got)
	}
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	mustAppend(t, s, a.ID, rateEvent(2, "rejected", float64(reset.Unix())))
	nearTime(t, sessionState(t, s, a.ID).ResumeAt, reset.Add(AgentResumeMargin), time.Second)
}

const signInText = "Failed to authenticate: this login reached its time limit and cannot be renewed. Run claude auth login to sign in again"

func TestAppendSignInFailureSetsRetry(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	mustAppend(t, s, a.ID, limitResult(1, at, signInText))
	got := sessionState(t, s, a.ID)
	nearTime(t, got.ResumeAt, at.Add(SignInRetryInterval), time.Second)
	if got.ResumeKind != model.ResumeKindSignIn {
		t.Fatalf("kind = %q", got.ResumeKind)
	}

	// Codex words it as a 401 in the turn's error result.
	b := nextSession(t, s)
	mustAppend(t, s, b.ID, limitResult(1, at, "unexpected status 401 Unauthorized: Missing bearer or basic authentication in header"))
	if got := sessionState(t, s, b.ID); got.ResumeAt == nil || got.ResumeKind != model.ResumeKindSignIn {
		t.Fatalf("codex 401: %v %q", got.ResumeAt, got.ResumeKind)
	}

	// A usage limit keeps its kind.
	c := nextSession(t, s)
	mustAppend(t, s, c.ID, limitResult(1, at, "Claude usage limit reached|resets at 3pm (Asia/Tokyo)"))
	if got := sessionState(t, s, c.ID); got.ResumeAt == nil || got.ResumeKind != model.ResumeKindUsageLimit {
		t.Fatalf("limit: %v %q", got.ResumeAt, got.ResumeKind)
	}
}

func TestAppendSignInFailureNeedsAutoResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if err := s.SetAgentAutoResume(t.Context(), "tester", false); err != nil {
		t.Fatal(err)
	}
	a := nextSession(t, s)
	mustAppend(t, s, a.ID, limitResult(1, time.Now(), signInText))
	if got := sessionState(t, s, a.ID).ResumeAt; got != nil {
		t.Fatalf("resume_at = %v with auto resume off", got)
	}
}

func signInSince(t *testing.T, s *Store, id string) string {
	t.Helper()
	var v string
	if err := s.db.QueryRowContext(t.Context(), `SELECT sign_in_since FROM agent_sessions WHERE id = ?`, id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSignInRetrySince(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	setState(t, s, a.ID, model.AgentIdle)
	first := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	mustAppend(t, s, a.ID, limitResult(1, first, signInText))
	want := formatTime(first)
	if got := signInSince(t, s, a.ID); got != want {
		t.Fatalf("since = %q, want %q", got, want)
	}
	// The resumer's message (an owner event) and the next failure keep the
	// first failure time, so the 24 hours run from the first one.
	later := first.Add(SignInRetryInterval)
	mustAppend(t, s, a.ID, ownerEvent(2, "user"), limitResult(3, later, signInText))
	if got := signInSince(t, s, a.ID); got != want {
		t.Fatalf("since after retry = %q, want %q", got, want)
	}
	nearTime(t, sessionState(t, s, a.ID).ResumeAt, later.Add(SignInRetryInterval), time.Second)

	mustAppend(t, s, a.ID, okResult(4))
	if got := signInSince(t, s, a.ID); got != "" {
		t.Fatalf("since after success = %q", got)
	}
}

func TestTakeSignInResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	now := time.Now().Truncate(time.Second)
	seed := func(since time.Time) *model.AgentSession {
		a := nextSession(t, s)
		setState(t, s, a.ID, model.AgentIdle)
		if _, err := s.db.ExecContext(t.Context(), `UPDATE agent_sessions SET resume_at = ?, resume_kind = 'sign_in', sign_in_since = ?, resume_count = 3 WHERE id = ?`,
			formatTime(now.Add(-time.Minute)), formatTime(since), a.ID); err != nil {
			t.Fatal(err)
		}
		return a
	}

	// The usage limit's count does not bound sign-in retries.
	a := seed(now.Add(-time.Hour))
	if out, err := s.TakeAgentResume(t.Context(), a.ID, now, 3); err != nil || out != ResumeSend {
		t.Fatalf("take = %v, %v", out, err)
	}
	if raw, n := rawResume(t, s, a.ID); raw != "" || n != 3 {
		t.Fatalf("after send: %q %d, want the count untouched", raw, n)
	}
	// A canceled claim comes back; one the owner cancelled does not.
	if err := s.RestoreAgentResume(t.Context(), a.ID, now.Add(-time.Minute), model.ResumeKindSignIn); err != nil {
		t.Fatal(err)
	}
	if raw, _ := rawResume(t, s, a.ID); raw == "" {
		t.Fatal("restore did not bring the retry back")
	}
	if out, _ := s.TakeAgentResume(t.Context(), a.ID, now, 3); out != ResumeSend {
		t.Fatalf("take = %v", out)
	}
	if err := s.ClearAgentResume(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAgentResume(t.Context(), a.ID, now.Add(-time.Minute), model.ResumeKindSignIn); err != nil {
		t.Fatal(err)
	}
	if raw, _ := rawResume(t, s, a.ID); raw != "" {
		t.Fatalf("restore revived a cancelled retry: %q", raw)
	}

	// Past 24 hours since the first failure the retries stop.
	old := seed(now.Add(-SignInGiveUp - time.Minute))
	if out, err := s.TakeAgentResume(t.Context(), old.ID, now, 3); err != nil || out != ResumeExpired {
		t.Fatalf("expired take = %v, %v", out, err)
	}
	if raw, _ := rawResume(t, s, old.ID); raw != "" || signInSince(t, s, old.ID) != "" {
		t.Fatalf("expired left state behind: %q %q", raw, signInSince(t, s, old.ID))
	}
}

func TestSignInKindInReads(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := nextSession(t, s)
	mustAppend(t, s, a.ID, limitResult(1, time.Now(), signInText))
	items, err := s.AgentAttention(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.SessionID == a.ID {
			if it.ResumeAt == nil || it.ResumeKind != model.ResumeKindSignIn {
				t.Fatalf("attention = %v %q", it.ResumeAt, it.ResumeKind)
			}
			return
		}
	}
	t.Fatal("session missing from attention")
}
