package store

import (
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

func agentStateOf(t *testing.T, s *Store, display string) string {
	t.Helper()
	task, err := s.GetTask(t.Context(), mustDisplayID(t, display))
	if err != nil {
		t.Fatal(err)
	}
	if task.AgentState == nil {
		return ""
	}
	return *task.AgentState
}

func TestAttentionMakesNeedsYou(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	setState(t, s, a.ID, model.AgentIdle)
	if got := agentStateOf(t, s, "MOD-1"); got != "your_turn" {
		t.Fatalf("before: agent_state = %q", got)
	}
	if err := s.SetAgentAttention(t.Context(), a.ID, model.AttentionCIFailing, "CI keeps failing"); err != nil {
		t.Fatal(err)
	}
	if got := agentStateOf(t, s, "MOD-1"); got != "needs_you" {
		t.Errorf("agent_state = %q, want needs_you", got)
	}
	items, err := s.AgentAttention(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Reason != "CI failing" || items[0].Badge != "needs_you" {
		t.Errorf("attention = %+v", items)
	}
	if got := sessionState(t, s, a.ID).Attention; got != "CI failing" {
		t.Errorf("session attention = %q", got)
	}
	// A second call must not add a second comment.
	if err := s.SetAgentAttention(t.Context(), a.ID, model.AttentionCIFailing, "CI keeps failing"); err != nil {
		t.Fatal(err)
	}
	cs, err := s.ListComments(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Actor != "fuda" || cs[0].Body != "CI keeps failing" {
		t.Errorf("comments = %+v", cs)
	}
}

func TestSetAttentionNotifies(t *testing.T) {
	s, r, a := notifierStore(t)
	setState(t, s, a.ID, model.AgentIdle)
	before := len(r.items())
	if err := s.SetAgentAttention(t.Context(), a.ID, model.AttentionCIFailing, "c"); err != nil {
		t.Fatal(err)
	}
	got := r.items()[before:]
	if len(got) != 1 || got[0].Badge != "needs_you" || got[0].Reason != "CI failing" {
		t.Fatalf("notifications = %+v", got)
	}
	// Setting it again changes nothing, so it stays quiet.
	if err := s.SetAgentAttention(t.Context(), a.ID, model.AttentionCIFailing, "c"); err != nil {
		t.Fatal(err)
	}
	if n := len(r.items()) - before; n != 1 {
		t.Errorf("notifications after repeat = %d", n)
	}
}

func TestBadgeFailedWinsOverAttention(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	setState(t, s, a.ID, model.AgentIdle)
	if err := s.SetAgentAttention(t.Context(), a.ID, model.AttentionConflict, "c"); err != nil {
		t.Fatal(err)
	}
	setState(t, s, a.ID, model.AgentFailed)
	if got := agentStateOf(t, s, "MOD-1"); got != "failed" {
		t.Errorf("agent_state = %q, want failed", got)
	}
}

func TestClearAttentionResetsCounters(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	a := newSession(t, s, "MOD-1")
	link := func(n int, branch string) string {
		t.Helper()
		_, err := s.LinkPullRequest(t.Context(), "me", id, model.LinkPullRequestInput{
			URL: "https://github.com/o/r/pull/" + string(rune('0'+n)), Branch: branch})
		if err != nil {
			t.Fatal(err)
		}
		var prID string
		if err := s.DB().QueryRow(`SELECT id FROM pull_requests WHERE number = ?`, n).Scan(&prID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB().Exec(`UPDATE pull_requests SET fix_requests = 2, resolve_requests = 3,
			resolve_requested_at = '2026-01-01T00:00:00Z', resolve_head = 'h', stale_conflict_reads = 4,
			fix_requested_at = '2026-01-01T00:00:00Z', fix_head = 'f', stale_fix_reads = 1,
			hold_until = '2026-01-01T00:00:00Z' WHERE id = ?`, prID); err != nil {
			t.Fatal(err)
		}
		return prID
	}
	owned, other := link(1, "b"), link(2, "elsewhere")
	setState(t, s, a.ID, model.AgentIdle)
	// An owner reply to an unmarked session (say, approving a tool call in a
	// resolve turn) must not reset what fuda is waiting on.
	if err := s.ClearAgentAttention(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	var fix0 int
	var at0, hold0 *string
	if err := s.DB().QueryRow(`SELECT fix_requests, resolve_requested_at, hold_until FROM pull_requests WHERE id = ?`, owned).
		Scan(&fix0, &at0, &hold0); err != nil {
		t.Fatal(err)
	}
	if fix0 != 2 || at0 == nil || hold0 == nil {
		t.Errorf("unmarked clear reset counters: fix %d resolve_requested_at %v hold %v", fix0, at0, hold0)
	}
	if err := s.SetAgentAttention(t.Context(), a.ID, model.AttentionConflict, "c"); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearAgentAttention(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got := sessionState(t, s, a.ID).Attention; got != "" {
		t.Errorf("attention = %q", got)
	}
	read := func(prID string) (fix, res, stale int, at, head string, hold *string, fixAt *string, fixHead string, staleFix int) {
		t.Helper()
		var at2 *string
		if err := s.DB().QueryRow(`SELECT fix_requests, resolve_requests, stale_conflict_reads,
			resolve_requested_at, resolve_head, hold_until, fix_requested_at, fix_head, stale_fix_reads
			FROM pull_requests WHERE id = ?`, prID).
			Scan(&fix, &res, &stale, &at2, &head, &hold, &fixAt, &fixHead, &staleFix); err != nil {
			t.Fatal(err)
		}
		if at2 != nil {
			at = *at2
		}
		return
	}
	fix, res, stale, at, head, hold, fixAt, fixHead, staleFix := read(owned)
	if fix != 0 || res != 0 || stale != 0 || at != "" || head != "" || hold != nil ||
		fixAt != nil || fixHead != "" || staleFix != 0 {
		t.Errorf("owned not reset: %d %d %d %q %q %v %v %q %d", fix, res, stale, at, head, hold, fixAt, fixHead, staleFix)
	}
	fix, res, stale, at, head, hold, fixAt, fixHead, staleFix = read(other)
	if fix != 2 || res != 3 || stale != 4 || at == "" || head != "h" || hold == nil ||
		fixAt == nil || fixHead != "f" || staleFix != 1 {
		t.Errorf("other changed: %d %d %d %q %q %v %v %q %d", fix, res, stale, at, head, hold, fixAt, fixHead, staleFix)
	}
}
