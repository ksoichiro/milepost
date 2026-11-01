package store

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

func TestParseLimitReset(t *testing.T) {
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
	if list, err := s.ListAgentSessions(t.Context(), a.TaskID); err != nil || list[0].ResumeAt != nil {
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
	s := newTestStore(t)
	stored, eff, err := s.AgentAutoResume(t.Context())
	if err != nil || stored != nil || !eff {
		t.Fatalf("unset: %v %v %v", stored, eff, err)
	}
	s.SetAgentAutoResumeDefault(false)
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
