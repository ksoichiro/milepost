package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func newSession(t *testing.T, s *Store, display string) *model.AgentSession {
	t.Helper()
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, display), model.NewAgentSession{
		ConversationID: "11111111-1111-1111-1111-111111111111", WorktreePath: "/tmp/wt", Branch: "b", BaseCommit: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func setState(t *testing.T, s *Store, id string, st model.AgentState) {
	t.Helper()
	if err := s.UpdateAgentSession(t.Context(), id, model.AgentSessionUpdate{State: &st}); err != nil {
		t.Fatal(err)
	}
}

func claudeEvent(seq int64, typ, payload string) model.AgentEvent {
	return model.AgentEvent{Seq: seq, Source: "claude", Type: typ, Payload: []byte(payload)}
}

func stateEvent(seq int64, state string) model.AgentEvent {
	return claudeEvent(seq, "system/session_state_changed",
		fmt.Sprintf(`{"type":"system","subtype":"session_state_changed","state":%q}`, state))
}

func hostExit(seq int64, payload string) model.AgentEvent {
	return model.AgentEvent{Seq: seq, Source: "host", Type: "host/exit", Payload: []byte(payload)}
}

func mustAppend(t *testing.T, s *Store, id string, evs ...model.AgentEvent) int {
	t.Helper()
	n, err := s.AppendAgentEvents(t.Context(), id, evs)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func sessionState(t *testing.T, s *Store, id string) *model.AgentSession {
	t.Helper()
	a, err := s.GetAgentSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCreateAgentSessionConflictsWhileLive(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	first := newSession(t, s, "MOD-1")
	setState(t, s, first.ID, model.AgentIdle)
	_, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{ConversationID: "c2"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	setState(t, s, first.ID, model.AgentStopped)
	second := newSession(t, s, "MOD-1")
	if second.State != model.AgentStarting || second.ID == first.ID {
		t.Errorf("second = %+v", second)
	}
	d, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.AgentSessions) != 2 || d.AgentSessions[0].ID != second.ID {
		t.Errorf("sessions = %+v, want newest first", d.AgentSessions)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'agent_session.started'`); n != 2 {
		t.Errorf("started events = %d", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE field = 'agent_session'`); n != 2 {
		t.Errorf("activity rows = %d", n)
	}
}

func TestCreateAgentSessionScheduleTrigger(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a, err := s.CreateAgentSession(t.Context(), "milepost-auto-start", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		ConversationID: "c1", Trigger: model.AgentTriggerSchedule})
	if err != nil {
		t.Fatal(err)
	}
	if a.Trigger != "schedule" {
		t.Errorf("trigger = %q", a.Trigger)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE field = 'agent_auto_start' AND new_value = ?`, a.ID); n != 1 {
		t.Errorf("agent_auto_start rows = %d", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE field = 'agent_session'`); n != 0 {
		t.Errorf("agent_session rows = %d", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'agent_session.started' AND json_extract(payload, '$.trigger') = 'schedule'`); n != 1 {
		t.Errorf("started events with trigger = %d", n)
	}
}

func TestCreateAgentSessionManualTriggerByDefault(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	if a.Trigger != "manual" {
		t.Errorf("trigger = %q, want manual", a.Trigger)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE field = 'agent_session' AND new_value = ?`, a.ID); n != 1 {
		t.Errorf("agent_session rows = %d", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE field = 'agent_auto_start'`); n != 0 {
		t.Errorf("agent_auto_start rows = %d", n)
	}
}

func TestCreateAgentSessionOnFinishedTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Done")})
	a := newSession(t, s, "MOD-1")
	if a.State != model.AgentStarting {
		t.Errorf("state = %s", a.State)
	}
}

func TestAppendAgentEventsDedupes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	evs := []model.AgentEvent{claudeEvent(1, "assistant", `{"type":"assistant"}`),
		claudeEvent(2, "assistant", `{"type":"assistant"}`), claudeEvent(3, "assistant", `{"type":"assistant"}`)}
	if n := mustAppend(t, s, a.ID, evs...); n != 3 {
		t.Fatalf("first inserted = %d", n)
	}
	if n := mustAppend(t, s, a.ID, evs...); n != 0 {
		t.Fatalf("second inserted = %d", n)
	}
	got, err := s.AgentEvents(t.Context(), a.ID, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Seq != 2 || got[1].Seq != 3 || string(got[0].Payload) != `{"type":"assistant"}` {
		t.Errorf("events = %+v", got)
	}
	if sessionState(t, s, a.ID).HostSeenAt == nil {
		t.Error("host_seen_at not set")
	}
}

func TestAgentEventsRange(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	var evs []model.AgentEvent
	for i := int64(1); i <= 10; i++ {
		evs = append(evs, claudeEvent(i, "assistant", `{"type":"assistant"}`))
	}
	mustAppend(t, s, a.ID, evs...)
	cases := []struct {
		name string
		r    model.AgentEventRange
		want []int64
	}{
		{"newest", model.AgentEventRange{Limit: 3, Latest: true}, []int64{8, 9, 10}},
		{"before", model.AgentEventRange{Before: 8, Limit: 3, Latest: true}, []int64{5, 6, 7}},
		{"head", model.AgentEventRange{Before: 3, Limit: 3, Latest: true}, []int64{1, 2}},
		{"after and before", model.AgentEventRange{After: 4, Before: 8, Limit: 10, Latest: true}, []int64{5, 6, 7}},
		{"oldest of range", model.AgentEventRange{After: 2, Before: 6, Limit: 2}, []int64{3, 4}},
		{"no limit", model.AgentEventRange{After: 7}, []int64{8, 9, 10}},
	}
	for _, c := range cases {
		got, err := s.AgentEventsRange(t.Context(), a.ID, c.r)
		if err != nil {
			t.Fatal(err)
		}
		seqs := []int64{}
		for _, e := range got {
			seqs = append(seqs, e.Seq)
		}
		if !slices.Equal(seqs, c.want) {
			t.Errorf("%s: seqs = %v, want %v", c.name, seqs, c.want)
		}
	}
}

func TestAppendDerivesState(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	for i, st := range []model.AgentState{model.AgentRunning, model.AgentRequiresAction, model.AgentIdle} {
		mustAppend(t, s, a.ID, stateEvent(int64(i+1), string(st)))
		if got := sessionState(t, s, a.ID).State; got != st {
			t.Fatalf("after %s: state = %s", st, got)
		}
	}
	// Several events in one batch apply in seq order, whatever the slice order.
	mustAppend(t, s, a.ID, stateEvent(5, "idle"), stateEvent(4, "running"))
	if got := sessionState(t, s, a.ID).State; got != model.AgentIdle {
		t.Errorf("batch state = %s, want idle", got)
	}
	mustAppend(t, s, a.ID, model.AgentEvent{Seq: 6, Source: "host", Type: "host/start", Payload: []byte(`{}`)})
	if got := sessionState(t, s, a.ID).State; got != model.AgentStarting {
		t.Errorf("after host/start: state = %s", got)
	}
}

// claude emits session_state_changed only with
// CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS set, so the other events must move the
// state on their own.
func TestAppendDerivesStateWithoutStateEvents(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	steps := []struct {
		ev   model.AgentEvent
		want model.AgentState
	}{
		{model.AgentEvent{Seq: 1, Source: "owner", Type: "user", Payload: []byte(`{"type":"user"}`)}, model.AgentRunning},
		{claudeEvent(2, "assistant", `{"type":"assistant"}`), model.AgentRunning},
		{claudeEvent(3, "control_request/can_use_tool", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool"}}`), model.AgentRequiresAction},
		{model.AgentEvent{Seq: 4, Source: "owner", Type: "control_response", Payload: []byte(`{"type":"control_response"}`)}, model.AgentRunning},
		{claudeEvent(5, "result/success", `{"type":"result","subtype":"success"}`), model.AgentIdle},
	}
	for _, st := range steps {
		mustAppend(t, s, a.ID, st.ev)
		if got := sessionState(t, s, a.ID).State; got != st.want {
			t.Fatalf("after %s: state = %s, want %s", st.ev.Type, got, st.want)
		}
	}
}

// claude streams the assistant message of a parallel tool call while an
// approval is still unanswered. That must not turn the session back to running,
// or the owner is never told to answer.
func TestAppendAssistantKeepsPendingApproval(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	steps := []struct {
		ev   model.AgentEvent
		want model.AgentState
	}{
		{claudeEvent(1, "assistant", `{"type":"assistant"}`), model.AgentRunning},
		{claudeEvent(2, "control_request/can_use_tool", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool"}}`), model.AgentRequiresAction},
		{claudeEvent(3, "assistant", `{"type":"assistant"}`), model.AgentRequiresAction},
		{model.AgentEvent{Seq: 4, Source: "owner", Type: "control_response", Payload: []byte(`{"type":"control_response"}`)}, model.AgentRunning},
		{claudeEvent(5, "assistant", `{"type":"assistant"}`), model.AgentRunning},
	}
	for _, st := range steps {
		mustAppend(t, s, a.ID, st.ev)
		if got := sessionState(t, s, a.ID).State; got != st.want {
			t.Fatalf("after seq %d %s: state = %s, want %s", st.ev.Seq, st.ev.Type, got, st.want)
		}
	}
}

// In auto mode claude can run the tool without the owner answering. Its
// tool_result with the request's tool_use_id then ends the wait, unless another
// request is still unanswered (a parallel tool call).
func TestAppendToolResultEndsSelfResolvedApproval(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	req := func(seq int64, id, toolUse string) model.AgentEvent {
		return claudeEvent(seq, "control_request/can_use_tool",
			fmt.Sprintf(`{"type":"control_request","request_id":%q,"request":{"subtype":"can_use_tool","tool_use_id":%q}}`, id, toolUse))
	}
	result := func(seq int64, toolUse string) model.AgentEvent {
		return claudeEvent(seq, "user",
			fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":"ok"}]}}`, toolUse))
	}
	steps := []struct {
		ev   model.AgentEvent
		want model.AgentState
	}{
		{claudeEvent(1, "assistant", `{"type":"assistant"}`), model.AgentRunning},
		{req(2, "r1", "t1"), model.AgentRequiresAction},
		{req(3, "r2", "t2"), model.AgentRequiresAction},
		// A replayed owner message (string content) is not a tool result.
		{claudeEvent(4, "user", `{"type":"user","message":{"content":"hi"}}`), model.AgentRequiresAction},
		{result(5, "t1"), model.AgentRequiresAction},
		{result(6, "t2"), model.AgentRunning},
	}
	for _, st := range steps {
		mustAppend(t, s, a.ID, st.ev)
		if got := sessionState(t, s, a.ID).State; got != st.want {
			t.Fatalf("after seq %d %s: state = %s, want %s", st.ev.Seq, st.ev.Type, got, st.want)
		}
	}
}

// claude ends a turn with a successful result while a background subagent
// still runs, and stays running by its session_state_changed events. Once a
// session has sent those, they decide; a successful result alone must not
// make the owner's turn.
func TestAppendSuccessResultWithStateEventsKeepsRunning(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	var pushed []model.AgentAttention
	s.SetAgentNotifier(func(at model.AgentAttention) { pushed = append(pushed, at) })
	mustAppend(t, s, a.ID, stateEvent(1, "running"), claudeEvent(2, "assistant", `{"type":"assistant"}`))
	mustAppend(t, s, a.ID, claudeEvent(3, "result/success", `{"type":"result","subtype":"success","is_error":false}`))
	if got := sessionState(t, s, a.ID).State; got != model.AgentRunning {
		t.Fatalf("after result: state = %s, want running", got)
	}
	if len(pushed) != 0 {
		t.Errorf("pushed = %+v, want none", pushed)
	}
	mustAppend(t, s, a.ID, stateEvent(4, "idle"))
	if got := sessionState(t, s, a.ID).State; got != model.AgentIdle {
		t.Errorf("after idle: state = %s, want idle", got)
	}
}

func backgroundTasksEvent(seq int64, n int) model.AgentEvent {
	tasks := make([]string, n)
	for i := range tasks {
		tasks[i] = fmt.Sprintf(`{"task_id":"t%d","task_type":"local_bash"}`, i)
	}
	return claudeEvent(seq, "system/background_tasks_changed",
		fmt.Sprintf(`{"type":"system","subtype":"background_tasks_changed","tasks":[%s]}`, strings.Join(tasks, ",")))
}

// claude sends idle at the end of a turn while a background task still runs,
// then resumes by itself when the task completes. The idle is not a turn for
// the owner, so it neither shows Your turn nor notifies.
func TestAppendIdleWhileBackgroundTaskRunsKeepsRunning(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	var pushed []model.AgentAttention
	s.SetAgentNotifier(func(at model.AgentAttention) { pushed = append(pushed, at) })
	mustAppend(t, s, a.ID, stateEvent(1, "running"), backgroundTasksEvent(2, 1))
	mustAppend(t, s, a.ID, claudeEvent(3, "result/success", `{"type":"result","subtype":"success","is_error":false}`), stateEvent(4, "idle"))
	if got := sessionState(t, s, a.ID).State; got != model.AgentRunning {
		t.Fatalf("idle with a background task: state = %s, want running", got)
	}
	// The task completes and claude resumes, then ends the turn for real.
	mustAppend(t, s, a.ID, backgroundTasksEvent(5, 0), stateEvent(6, "running"))
	mustAppend(t, s, a.ID, claudeEvent(7, "result/success", `{"type":"result","subtype":"success","is_error":false}`), stateEvent(8, "idle"))
	if got := sessionState(t, s, a.ID).State; got != model.AgentIdle {
		t.Errorf("idle without background tasks: state = %s, want idle", got)
	}
	if len(pushed) != 1 {
		t.Errorf("pushed = %d, want 1 (only the final idle)", len(pushed))
	}
}

// A new host process starts without the background tasks of the old one, so
// the list from before a restart must not hold back the first idle.
func TestAppendIdleAfterHostStartIgnoresOldBackgroundTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "running"), backgroundTasksEvent(2, 1))
	mustAppend(t, s, a.ID, model.AgentEvent{Seq: 3, Source: "host", Type: "host/start", Payload: []byte(`{}`)}, stateEvent(4, "running"), stateEvent(5, "idle"))
	if got := sessionState(t, s, a.ID).State; got != model.AgentIdle {
		t.Errorf("state = %s, want idle", got)
	}
}

// An error result (a usage limit, an interrupt) still ends the turn, so a
// limit is not missed if claude sends no idle after it.
func TestAppendErrorResultWithStateEventsIdles(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "running"))
	mustAppend(t, s, a.ID, claudeEvent(2, "result/error_during_execution", `{"type":"result","subtype":"error_during_execution","is_error":true}`))
	if got := sessionState(t, s, a.ID).State; got != model.AgentIdle {
		t.Errorf("state = %s, want idle", got)
	}
}

func TestAppendResendDoesNotRewindState(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "running"))
	mustAppend(t, s, a.ID, stateEvent(2, "idle"))
	mustAppend(t, s, a.ID, stateEvent(1, "running"))
	if got := sessionState(t, s, a.ID).State; got != model.AgentIdle {
		t.Errorf("state = %s, want idle", got)
	}
}

func TestHostExitAfterIdleStops(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "idle"), hostExit(2, `{"code":0}`))
	if got := sessionState(t, s, a.ID); got.State != model.AgentStopped {
		t.Errorf("state = %s, want stopped", got.State)
	}
}

// The host starts its idle timer at a successful result, while the store may
// still say running (a session that sends state events waits for its idle
// event). The timeout is not a failure either way.
func TestHostExitIdleTimeoutStopsWhateverTheState(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "running"), hostExit(2, `{"code":-1,"reason":"idle_timeout"}`))
	if got := sessionState(t, s, a.ID); got.State != model.AgentStopped || got.StateDetail != "" {
		t.Errorf("session = %s %q, want stopped", got.State, got.StateDetail)
	}
	b := newSession(t, s, "MOD-1")
	mustAppend(t, s, b.ID, stateEvent(1, "running"), hostExit(2, `{"code":-1,"reason":"claude_exited"}`))
	if got := sessionState(t, s, b.ID); got.State != model.AgentFailed {
		t.Errorf("claude_exited state = %s, want failed", got.State)
	}
}

func TestHostExitMidTurnFails(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "running"), hostExit(2, `{"code":1,"message":"boom"}`))
	if got := sessionState(t, s, a.ID); got.State != model.AgentFailed || got.StateDetail != "boom" {
		t.Errorf("session = %s %q", got.State, got.StateDetail)
	}
	b := newSession(t, s, "MOD-1")
	mustAppend(t, s, b.ID, stateEvent(1, "running"), hostExit(2, `{"code":1}`))
	if got := sessionState(t, s, b.ID); got.State != model.AgentFailed || got.StateDetail != "The agent process ended unexpectedly" {
		t.Errorf("session = %s %q", got.State, got.StateDetail)
	}
}

func TestFinishedSessionKeepsState(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	setState(t, s, a.ID, model.AgentFinished)
	if n := mustAppend(t, s, a.ID, stateEvent(1, "running"), hostExit(2, `{"code":0}`)); n != 2 {
		t.Errorf("inserted = %d, want 2", n)
	}
	if got := sessionState(t, s, a.ID).State; got != model.AgentFinished {
		t.Errorf("state = %s, want finished", got)
	}
}

func TestAgentStateOnTaskRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	want := map[model.AgentState]string{
		model.AgentStarting: "working", model.AgentRunning: "working", model.AgentRequiresAction: "needs_you",
		model.AgentIdle: "your_turn", model.AgentStopped: "your_turn", model.AgentFailed: "failed",
	}
	n := 0
	for st, badge := range want {
		n++
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: string(st)})
		a := newSession(t, s, fmt.Sprintf("MOD-%d", n))
		setState(t, s, a.ID, st)
		d, err := s.GetTask(t.Context(), mustDisplayID(t, fmt.Sprintf("MOD-%d", n)))
		if err != nil {
			t.Fatal(err)
		}
		if d.AgentState == nil || *d.AgentState != badge {
			t.Errorf("%s: agent_state = %v, want %s", st, d.AgentState, badge)
		}
	}
	// Finished and absent sessions give null. The newest non-finished one wins.
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "none"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "fin"})
	fin := newSession(t, s, fmt.Sprintf("MOD-%d", n+2))
	setState(t, s, fin.ID, model.AgentFinished)
	for _, id := range []string{fmt.Sprintf("MOD-%d", n+1), fmt.Sprintf("MOD-%d", n+2)} {
		d, err := s.GetTask(t.Context(), mustDisplayID(t, id))
		if err != nil {
			t.Fatal(err)
		}
		if d.AgentState != nil {
			t.Errorf("%s: agent_state = %v, want nil", id, *d.AgentState)
		}
	}
	newer := newSession(t, s, fmt.Sprintf("MOD-%d", n+2))
	setState(t, s, newer.ID, model.AgentFailed)
	rows, err := s.ListTasks(t.Context(), model.ListOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows.Items {
		if r.Title == "fin" {
			found = true
			if r.AgentState == nil || *r.AgentState != "failed" {
				t.Errorf("list row agent_state = %v", r.AgentState)
			}
		}
	}
	if !found {
		t.Error("fin row missing from list")
	}
}

func TestRecordAgentFinish(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("In Progress")})
	id := mustDisplayID(t, "MOD-1")
	old := newSession(t, s, "MOD-1")
	setState(t, s, old.ID, model.AgentStopped)
	done := newSession(t, s, "MOD-1")
	setState(t, s, done.ID, model.AgentFinished)
	cur := newSession(t, s, "MOD-1")
	setState(t, s, cur.ID, model.AgentIdle)
	d, err := s.RecordAgentFinish(t.Context(), "owner", id, "Merged https://example.com/pull/1", "")
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusCategory != model.CategoryDone {
		t.Errorf("status = %s (%s)", d.StatusName, d.StatusCategory)
	}
	if len(d.Comments) != 1 || d.Comments[0].Body != "Merged https://example.com/pull/1" {
		t.Errorf("comments = %+v", d.Comments)
	}
	for _, a := range d.AgentSessions {
		if a.State != model.AgentFinished || (a.ID != done.ID && a.FinishedAt == nil) {
			t.Errorf("session %s = %s, finished_at %v", a.ID, a.State, a.FinishedAt)
		}
	}
	if d.AgentState != nil {
		t.Errorf("agent_state = %v", *d.AgentState)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM activity WHERE task_id = ? AND field = 'agent_session' AND new_value = 'finished'`, task.ID); n != 2 {
		t.Errorf("finish activity rows = %d, want 2", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'agent_session.finished'`); n != 1 {
		t.Errorf("finished events = %d", n)
	}
	// Finishing a done task again keeps its status.
	d, err = s.RecordAgentFinish(t.Context(), "owner", id, "again", "")
	if err != nil || d.StatusCategory != model.CategoryDone {
		t.Fatalf("second finish: %v, %+v", err, d)
	}
}

func TestRecordAgentFinishStatusChoice(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for i := 0; i < 3; i++ {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("In Progress")})
	}
	// A chosen status wins over the first done one.
	d, err := s.RecordAgentFinish(t.Context(), "owner", mustDisplayID(t, "MOD-1"), "c", "Canceled")
	if err != nil || d.StatusName != "Canceled" {
		t.Fatalf("explicit status = %+v, %v", d, err)
	}
	// Choosing the current status leaves the task as is.
	d, err = s.RecordAgentFinish(t.Context(), "owner", mustDisplayID(t, "MOD-2"), "c", "In Progress")
	if err != nil || d.StatusName != "In Progress" {
		t.Fatalf("current status = %+v, %v", d, err)
	}
	// An unknown name changes nothing.
	_, err = s.RecordAgentFinish(t.Context(), "owner", mustDisplayID(t, "MOD-3"), "c", "Nope")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown status = %v, want ErrInvalid", err)
	}
	if d, _ := s.GetTask(t.Context(), mustDisplayID(t, "MOD-3")); d.StatusName != "In Progress" || len(d.Comments) != 0 {
		t.Errorf("task changed: %s, %d comments", d.StatusName, len(d.Comments))
	}
}

func TestPendingAnswerExists(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, model.AgentEvent{Seq: 1, Source: "owner", Type: "control_response",
		Payload: []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"r1"}}`)},
		claudeEvent(2, "control_response", `{"type":"control_response","response":{"request_id":"r2"}}`))
	for id, want := range map[string]bool{"r1": true, "r2": false, "r3": false} {
		got, err := s.PendingAnswerExists(t.Context(), a.ID, id)
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", id, got, err, want)
		}
	}
}

func TestPendingAnswerExistsReusedRequestID(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	req := func(seq int64) model.AgentEvent {
		return claudeEvent(seq, "control_request/can_use_tool", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool"}}`)
	}
	mustAppend(t, s, a.ID, req(1), model.AgentEvent{Seq: 2, Source: "owner", Type: "control_response",
		Payload: []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"r1"}}`)})
	if got, err := s.PendingAnswerExists(t.Context(), a.ID, "r1"); err != nil || !got {
		t.Fatalf("before reuse = %v, %v; want true", got, err)
	}
	// After a resume claude numbers its requests from the start again.
	mustAppend(t, s, a.ID, req(3))
	if got, err := s.PendingAnswerExists(t.Context(), a.ID, "r1"); err != nil || got {
		t.Fatalf("after reuse = %v, %v; want false", got, err)
	}
	seq, err := s.AgentRequestSeq(t.Context(), a.ID, "r1")
	if err != nil || seq != 3 {
		t.Fatalf("request seq = %d, %v; want 3", seq, err)
	}
}

func TestLiveAgentSessions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "y"})
	a := newSession(t, s, "MOD-1")
	b := newSession(t, s, "MOD-2")
	setState(t, s, b.ID, model.AgentStopped)
	live, err := s.LiveAgentSessions(t.Context())
	if err != nil || len(live) != 1 || live[0].ID != a.ID {
		t.Errorf("live = %+v, %v", live, err)
	}
}

func TestAppendForDeletedTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, stateEvent(1, "running"))
	if err := s.DeleteTask(t.Context(), "owner", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendAgentEvents(t.Context(), a.ID, []model.AgentEvent{stateEvent(2, "idle")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM agent_events`); n != 0 {
		t.Errorf("events left = %d", n)
	}
}

func TestAgentHostInfo(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		ConversationID: "c1", WorktreePath: "/tmp/wt", Model: "opus", PermissionMode: "auto", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.AgentHostInfo(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := model.AgentHostInfo{Backend: model.AgentBackendClaude, Worktree: "/tmp/wt", ConversationID: "c1", Model: "opus", PermissionMode: "auto", Prompt: "Go", Kind: model.AgentKindTask}
	if !reflect.DeepEqual(*info, want) {
		t.Errorf("info = %+v", info)
	}
	mustAppend(t, s, a.ID, hostExit(1, `{}`))
	if info, _ = s.AgentHostInfo(t.Context(), a.ID); info.Resume || info.Prompt != "Go" || info.LastSeq != 1 {
		t.Errorf("after a host event = %+v", info)
	}
	mustAppend(t, s, a.ID, claudeEvent(2, "system/init", `{"type":"system","subtype":"init"}`))
	if info, _ = s.AgentHostInfo(t.Context(), a.ID); !info.Resume || info.Prompt != "" || info.LastSeq != 2 {
		t.Errorf("after a claude event = %+v", info)
	}
	mustAppend(t, s, a.ID, claudeEvent(3, "rate_limit_event", rateLimit("allowed", 0.08, 0.5, 1793422800)))
	if info, _ = s.AgentHostInfo(t.Context(), a.ID); info.LastSeq != 3 {
		t.Errorf("after a stored-only rate limit LastSeq = %d", info.LastSeq)
	}
	if _, err := s.AgentHostInfo(t.Context(), "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session = %v", err)
	}
}

func rateLimit(status string, five, seven float64, resets int64) string {
	return fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":%q,"resetsAt":%d,"rateLimitType":"five_hour","unifiedWindows":{`+
		`"five_hour":{"utilization":%v,"resetsAt":%d,"status":%q},"seven_day":{"utilization":%v,"resetsAt":%d,"status":%q}}}}`,
		status, resets, five, resets, status, seven, resets+3600, status)
}

func latestRateLimit(t *testing.T, s *Store) model.AgentRateLimit {
	t.Helper()
	rl, err := s.LatestAgentRateLimit(t.Context(), model.LocalRunnerID, "")
	if err != nil {
		t.Fatal(err)
	}
	return rl
}

func TestAppendRateLimitAllowed(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	if n := mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.08, 0.5, 1793422800))); n != 0 {
		t.Errorf("inserted = %d", n)
	}
	if evs, _ := s.AgentEvents(t.Context(), a.ID, 0, 0); len(evs) != 0 {
		t.Errorf("events = %v", evs)
	}
	rl := latestRateLimit(t, s)
	if rl.ReceivedAt == nil || rl.FiveHour == nil || rl.SevenDay == nil {
		t.Fatalf("rate limit = %+v", rl)
	}
	if rl.FiveHour.Utilization != 0.08 || rl.SevenDay.Utilization != 0.5 {
		t.Errorf("utilization = %v / %v", rl.FiveHour.Utilization, rl.SevenDay.Utilization)
	}
	if want := time.Unix(1793422800, 0).UTC(); !rl.FiveHour.ResetsAt.Equal(want) {
		t.Errorf("resets_at = %v, want %v", rl.FiveHour.ResetsAt, want)
	}
	if rl.FiveHour.Status != "allowed" {
		t.Errorf("status = %q", rl.FiveHour.Status)
	}
}

func TestLatestAgentRateLimitToleratesUnexpectedWindows(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	payload := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1793476800,"rateLimitType":"five_hour","unifiedWindows":{` +
		`"seven_day_overage_included":false,` +
		`"five_hour":{"utilization":0.2,"resetsAt":1793476800.5,"status":"allowed"}}}}`
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", payload))
	rl := latestRateLimit(t, s)
	if rl.FiveHour == nil || rl.FiveHour.Utilization != 0.2 {
		t.Fatalf("five hour = %+v", rl.FiveHour)
	}
	if want := time.Unix(1793476800, 0).UTC(); !rl.FiveHour.ResetsAt.Equal(want) {
		t.Errorf("resets_at = %v, want %v", rl.FiveHour.ResetsAt, want)
	}
	if rl.SevenDay != nil {
		t.Errorf("seven day = %+v, want nil", rl.SevenDay)
	}
}

func TestAppendRateLimitRejectedIsAlsoStored(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	if n := mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("rejected", 1, 0.5, 1793422800))); n != 1 {
		t.Errorf("inserted = %d", n)
	}
	evs, _ := s.AgentEvents(t.Context(), a.ID, 0, 0)
	if len(evs) != 1 || evs[0].Type != "rate_limit_event" {
		t.Errorf("events = %v", evs)
	}
	if rl := latestRateLimit(t, s); rl.FiveHour == nil || rl.FiveHour.Utilization != 1 {
		t.Errorf("rate limit = %+v", rl)
	}
}

func TestAppendRateLimitWithoutWindowsKeepsValue(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.08, 0.5, 1793422800)))
	n := mustAppend(t, s, a.ID, claudeEvent(2, "rate_limit_event", `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}`))
	if n != 1 {
		t.Errorf("inserted = %d", n)
	}
	if rl := latestRateLimit(t, s); rl.FiveHour == nil || rl.FiveHour.Utilization != 0.08 {
		t.Errorf("rate limit = %+v", rl)
	}
}

func TestAppendRateLimitResendKeepsReceivedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.08, 0.5, 1793422800)))
	first := latestRateLimit(t, s).ReceivedAt
	time.Sleep(2 * time.Millisecond)
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.08, 0.5, 1793422800)))
	if got := latestRateLimit(t, s).ReceivedAt; first == nil || got == nil || !got.Equal(*first) {
		t.Errorf("received_at = %v, want %v", got, first)
	}
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.9, 0.5, 1793422800)))
	if rl := latestRateLimit(t, s); rl.FiveHour.Utilization != 0.08 {
		t.Errorf("a resent seq changed the value to %v", rl.FiveHour.Utilization)
	}
}

func TestLatestAgentRateLimitAcrossSessions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	if rl := latestRateLimit(t, s); rl.ReceivedAt != nil || rl.FiveHour != nil || rl.SevenDay != nil {
		t.Errorf("empty store = %+v", rl)
	}
	a := newSession(t, s, "MOD-1")
	b := newSession(t, s, "MOD-2")
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.1, 0.5, 1793422800)))
	time.Sleep(2 * time.Millisecond)
	mustAppend(t, s, b.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.3, 0.5, 1793422800)))
	if rl := latestRateLimit(t, s); rl.FiveHour.Utilization != 0.3 {
		t.Errorf("newest = %v, want 0.3", rl.FiveHour.Utilization)
	}
	time.Sleep(2 * time.Millisecond)
	mustAppend(t, s, a.ID, claudeEvent(2, "rate_limit_event", rateLimit("allowed", 0.4, 0.5, 1793422800)))
	if rl := latestRateLimit(t, s); rl.FiveHour.Utilization != 0.4 {
		t.Errorf("newest = %v, want 0.4", rl.FiveHour.Utilization)
	}
}

func TestAgentRateLimitIsPerBackend(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "claude"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "codex"})
	cl := newSession(t, s, "MOD-1")
	cx, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-2"), model.NewAgentSession{
		Backend: model.AgentBackendCodex, WorktreePath: "/tmp/wt2", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 2, 0, 0, 0, time.UTC)
	mustAppend(t, s, cl.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.1, 0.5, 1793422800)))
	time.Sleep(2 * time.Millisecond)
	// The Codex report is the newest, but the Claude meters must not show it.
	mustAppend(t, s, cx.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.7, 0.2, 1793422800)))
	if rl := latestRateLimit(t, s); rl.FiveHour.Utilization != 0.1 {
		t.Errorf("claude = %v, want 0.1", rl.FiveHour.Utilization)
	}
	rl, err := s.LatestAgentRateLimit(t.Context(), model.LocalRunnerID, model.AgentBackendCodex)
	if err != nil {
		t.Fatal(err)
	}
	if rl.FiveHour == nil || rl.FiveHour.Utilization != 0.7 || rl.SevenDay.Utilization != 0.2 {
		t.Errorf("codex = %+v", rl)
	}

	// A Codex rejection does not stop work on Claude, and the other way round.
	rej := claudeEvent(2, "rate_limit_event", rateLimit("rejected", 1, 0.2, 1793422800))
	rej.CreatedAt = at
	mustAppend(t, s, cx.ID, rej)
	for backend, want := range map[string]bool{"": false, model.AgentBackendClaude: false, model.AgentBackendCodex: true} {
		got, _, err := s.AgentRateLimitRejectedUntil(t.Context(), at.Add(-time.Hour), model.LocalRunnerID, backend)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("rejected for %q = %v, want %v", backend, got, want)
		}
	}
}

func TestAgentAttention(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, title := range []string{"working", "question", "approval", "old", "fin", "none"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	newSession(t, s, "MOD-1")
	q := newSession(t, s, "MOD-2")
	mustAppend(t, s, q.ID,
		claudeEvent(1, "control_request/can_use_tool", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash"}}`),
		claudeEvent(2, "control_request/can_use_tool", `{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion"}}`))
	ap := newSession(t, s, "MOD-3")
	mustAppend(t, s, ap.ID,
		claudeEvent(1, "control_request/can_use_tool", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion"}}`),
		model.AgentEvent{Seq: 2, Source: "owner", Type: "control_response", Payload: []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"r1"}}`)},
		claudeEvent(3, "control_request/can_use_tool", `{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"Edit"}}`))
	// An older failed session is hidden by the newer idle one.
	old := newSession(t, s, "MOD-4")
	setState(t, s, old.ID, model.AgentFailed)
	newer := newSession(t, s, "MOD-4")
	setState(t, s, newer.ID, model.AgentIdle)
	fin := newSession(t, s, "MOD-5")
	setState(t, s, fin.ID, model.AgentFinished)

	got, err := s.AgentAttention(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		session, display, prefix, title, badge string
		question                               bool
	}
	want := []row{
		{q.ID, "MOD-2", "MOD", "question", "needs_you", true},
		{ap.ID, "MOD-3", "MOD", "approval", "needs_you", false},
		{newer.ID, "MOD-4", "MOD", "old", "your_turn", false},
	}
	var rows []row
	for _, a := range got {
		if a.Badge == "working" {
			if a.DisplayID != "MOD-1" || a.Question {
				t.Errorf("working row = %+v", a)
			}
			if a.StartedAt.IsZero() || time.Since(a.StartedAt) > time.Minute {
				t.Errorf("working row StartedAt = %v, want the session start", a.StartedAt)
			}
			continue
		}
		rows = append(rows, row{a.SessionID, a.DisplayID, a.ProjectPrefix, a.Title, a.Badge, a.Question})
	}
	if len(got) != 4 || fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Errorf("attention = %+v, want working MOD-1 and %+v", got, want)
	}
}

func mustRepoProject(t *testing.T, s *Store, prefix string) *model.Project {
	t.Helper()
	p, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{
		Prefix: prefix, Name: prefix + " project", RepoPath: ptr(t.TempDir())})
	if err != nil {
		t.Fatalf("CreateProject(%s): %v", prefix, err)
	}
	return p
}

// enableAgentAutoStart turns agent_auto_start on for the projects.
func enableAgentAutoStart(t *testing.T, s *Store, prefixes ...string) {
	t.Helper()
	for _, prefix := range prefixes {
		if _, err := s.UpdateProject(t.Context(), "tester", prefix, model.UpdateProjectInput{AgentAutoStart: ptr(true)}); err != nil {
			t.Fatalf("enable agent_auto_start on %s: %v", prefix, err)
		}
	}
}

func candidateIDs(t *testing.T, s *Store, triedSince time.Time) []string {
	t.Helper()
	got, err := s.AutoStartCandidates(t.Context(), triedSince)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, c := range got {
		ids = append(ids, c.DisplayID.String())
	}
	return ids
}

func TestAutoStartCandidates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	a := mustRepoProject(t, s, "AAA")
	mustRepoProject(t, s, "BBB")
	mustProject(t, s, "NOR")
	mustRepoProject(t, s, "OTH") // agent_auto_start stays off
	mustRepoProject(t, s, "ARC")
	enableAgentAutoStart(t, s, "AAA", "BBB", "ARC")
	// A project without a repository cannot be switched on.
	if _, err := s.UpdateProject(t.Context(), "tester", "NOR", model.UpdateProjectInput{AgentAutoStart: ptr(true)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("agent_auto_start without repo_path err = %v, want ErrInvalid", err)
	}
	todo := func(prefix, title, prio string) {
		t.Helper()
		in := model.CreateTaskInput{Title: title, Status: ptr("Todo")}
		if prio != "" {
			in.Priority = ptr(prio)
		}
		mustTask(t, s, prefix, in)
	}
	todo("AAA", "none", "")                                                             // AAA-1
	todo("AAA", "p2 first", "P2")                                                       // AAA-2
	todo("AAA", "p2 second", "P2")                                                      // AAA-3
	todo("BBB", "p1", "P1")                                                             // BBB-1
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "backlog", Priority: ptr("P0")}) // AAA-4
	for _, st := range []string{"Waiting", "In Progress"} {
		mustTask(t, s, "AAA", model.CreateTaskInput{Title: st, Status: ptr(st), Priority: ptr("P0")}) // AAA-5, AAA-6
	}
	todo("NOR", "no repo", "P0")  // NOR-1
	todo("OTH", "other", "P0")    // OTH-1
	todo("ARC", "archived", "P0") // ARC-1
	if _, err := s.UpdateProject(t.Context(), "tester", "ARC", model.UpdateProjectInput{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	todo("BBB", "idle", "P0") // BBB-2
	setState(t, s, newSession(t, s, "BBB-2").ID, model.AgentIdle)
	todo("BBB", "failed manual", "P3") // BBB-3
	setState(t, s, newSession(t, s, "BBB-3").ID, model.AgentFailed)
	todo("BBB", "failed schedule", "P3") // BBB-4
	sched, err := s.CreateAgentSession(t.Context(), "milepost-auto-start", mustDisplayID(t, "BBB-4"), model.NewAgentSession{
		ConversationID: "22222222-2222-2222-2222-222222222222", Trigger: model.AgentTriggerSchedule})
	if err != nil {
		t.Fatal(err)
	}
	setState(t, s, sched.ID, model.AgentFailed)
	// Reverse the P2 ranks so rank, not number, decides inside a priority.
	if _, err := s.MoveTask(t.Context(), "tester", mustDisplayID(t, "AAA-3"), model.MoveInput{Before: ptr("AAA-2")}); err != nil {
		t.Fatal(err)
	}

	got := candidateIDs(t, s, time.Now().Add(-time.Hour))
	want := []string{"BBB-1", "AAA-3", "AAA-2", "BBB-3", "AAA-1"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("candidates since an hour ago = %v, want %v", got, want)
	}
	got = candidateIDs(t, s, time.Now().Add(time.Hour))
	want = []string{"BBB-1", "AAA-3", "AAA-2", "BBB-3", "BBB-4", "AAA-1"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("candidates since an hour ahead = %v, want %v", got, want)
	}

	all, err := s.AutoStartCandidates(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// BBB-1 (P1) is first, then the reordered AAA-3.
	if len(all) < 2 || all[1].Title != "p2 second" || all[1].Prefix != "AAA" || all[1].RepoPath != *a.RepoPath {
		t.Errorf("candidates = %+v", all)
	}
	// Switched off, a project drops out.
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AgentAutoStart: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range candidateIDs(t, s, time.Now()) {
		if strings.HasPrefix(id, "AAA-") {
			t.Errorf("AAA is off but %s is a candidate", id)
		}
	}
}

func TestWorkingAgentSessions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	states := []model.AgentState{model.AgentStarting, model.AgentRunning, model.AgentRequiresAction,
		model.AgentIdle, model.AgentStopped, model.AgentFailed}
	for i, st := range states {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
		a := newSession(t, s, fmt.Sprintf("MOD-%d", i+1))
		if st != model.AgentStarting {
			setState(t, s, a.ID, st)
		}
	}
	n, err := s.WorkingAgentSessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("working = %d, want 2 (starting and running)", n)
	}
}

func TestAgentRateLimitRejectedUntil(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	at := time.Date(2026, 11, 2, 2, 0, 0, 0, time.UTC)
	ev := func(seq int64, status, extra string) model.AgentEvent {
		e := claudeEvent(seq, "rate_limit_event",
			fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":%q%s}}`, status, extra))
		e.CreatedAt = at
		return e
	}
	mustAppend(t, s, a.ID, ev(1, "allowed", `,"resetsAt":1`))
	check := func(since time.Time, backend string, wantFound bool, wantUntil time.Time) {
		t.Helper()
		found, until, err := s.AgentRateLimitRejectedUntil(t.Context(), since, model.LocalRunnerID, backend)
		if err != nil {
			t.Fatal(err)
		}
		if found != wantFound || !until.Equal(wantUntil) {
			t.Errorf("rejected since %v on %q = %v until %v, want %v until %v", since, backend, found, until, wantFound, wantUntil)
		}
	}
	check(at.Add(-time.Hour), "", false, time.Time{})
	// No usable reset time: found, zero until.
	mustAppend(t, s, a.ID, ev(2, "rejected", ``))
	check(at.Add(-time.Hour), "", true, time.Time{})
	// The latest reset of the rejections wins, and a fractional one is read.
	mustAppend(t, s, a.ID, ev(3, "rejected", `,"resetsAt":1793422800.5`), ev(4, "rejected", `,"resetsAt":1793422000`))
	check(at, "claude", true, time.Unix(1793422800, 0).UTC())
	check(at.Add(time.Minute), "", false, time.Time{})
	// Each backend has its own limit.
	check(at.Add(-time.Hour), "codex", false, time.Time{})
	// A rejection from before since still holds while its reset is ahead.
	future := time.Now().Add(time.Hour).Truncate(time.Second)
	mustAppend(t, s, a.ID, ev(5, "rejected", fmt.Sprintf(`,"resetsAt":%d`, future.Unix())))
	check(at.Add(time.Minute), "", true, future.UTC())
}

func TestAgentFirstResult(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	check := func(id string, wantFound, wantErr bool, wantDetail string) {
		t.Helper()
		found, isErr, detail, err := s.AgentFirstResult(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if found != wantFound || isErr != wantErr || detail != wantDetail {
			t.Errorf("first result = %v %v %q, want %v %v %q", found, isErr, detail, wantFound, wantErr, wantDetail)
		}
	}
	session := func(n int, evs ...model.AgentEvent) string {
		t.Helper()
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
		a := newSession(t, s, fmt.Sprintf("MOD-%d", n))
		if len(evs) > 0 {
			mustAppend(t, s, a.ID, evs...)
		}
		return a.ID
	}

	check(session(1, claudeEvent(1, "assistant", `{"type":"assistant"}`)), false, false, "")
	// Only the first result counts, a later success does not hide it.
	check(session(2,
		claudeEvent(1, "result/error_during_execution", `{"type":"result","subtype":"error_during_execution","is_error":true}`),
		claudeEvent(2, "result/success", `{"type":"result","subtype":"success","is_error":false,"result":"done"}`)),
		true, true, "error_during_execution")
	check(session(3,
		claudeEvent(1, "result/success", `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached"}`)),
		true, true, "Claude AI usage limit reached")
	check(session(4,
		claudeEvent(1, "result/success", `{"type":"result","subtype":"success","is_error":false,"result":"done"}`),
		claudeEvent(2, "result/error_max_turns", `{"type":"result","subtype":"error_max_turns","is_error":true}`)),
		true, false, "done")
}

func TestAgentSessionLocalFiles(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	got, err := s.AgentSessionLocalFiles(t.Context(), a.ID)
	if err != nil || !slices.Equal(got, model.DefaultAgentLocalFiles) {
		t.Fatalf("default = %v, %v", got, err)
	}
	custom := []string{".env.local", "notes/*.md"}
	if _, err := s.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{AgentLocalFiles: &custom}); err != nil {
		t.Fatal(err)
	}
	got, err = s.AgentSessionLocalFiles(t.Context(), a.ID)
	if err != nil || !slices.Equal(got, custom) {
		t.Fatalf("custom = %v, %v", got, err)
	}
	if _, err := s.AgentSessionLocalFiles(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session: %v, want ErrNotFound", err)
	}
}

func TestCodexSessionLearnsThreadIDFromInit(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		Backend: model.AgentBackendCodex, WorktreePath: "/tmp/wt", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Backend != model.AgentBackendCodex || a.ConversationID != "" {
		t.Fatalf("new codex session = backend %q, conversation %q", a.Backend, a.ConversationID)
	}
	mustAppend(t, s, a.ID, claudeEvent(1, "system/init", `{"type":"system","subtype":"init","session_id":"thread-1"}`))
	if got := sessionState(t, s, a.ID); got.ConversationID != "thread-1" {
		t.Errorf("conversation ID = %q", got.ConversationID)
	}
	info, err := s.AgentHostInfo(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Backend != model.AgentBackendCodex || info.ConversationID != "thread-1" || !info.Resume {
		t.Errorf("host info = %+v", info)
	}
}

func TestClaudeSessionKeepsItsIDOnInit(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, claudeEvent(1, "system/init", `{"type":"system","subtype":"init","session_id":"other"}`))
	if got := sessionState(t, s, a.ID); got.ConversationID != "11111111-1111-1111-1111-111111111111" || got.Backend != model.AgentBackendClaude {
		t.Errorf("session = %q / %q", got.ConversationID, got.Backend)
	}
}

func TestCodexSessionWithoutThreadIDStartsOver(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		Backend: model.AgentBackendCodex, WorktreePath: "/tmp/wt", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	// An init event without a session_id leaves nothing to resume.
	mustAppend(t, s, a.ID, claudeEvent(1, "system/init", `{"type":"system","subtype":"init"}`))
	info, err := s.AgentHostInfo(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Resume || info.Prompt != "Go" {
		t.Errorf("host info = %+v", info)
	}
	mustAppend(t, s, a.ID, claudeEvent(2, "system/init", `{"type":"system","subtype":"init","session_id":"t1"}`),
		claudeEvent(3, "system/init", `{"type":"system","subtype":"init","session_id":"t2"}`))
	if got := sessionState(t, s, a.ID); got.ConversationID != "t1" {
		t.Errorf("a later init replaced the thread ID: %q", got.ConversationID)
	}
}

func TestAutoStartCandidatesWaitForPrerequisites(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	enableAgentAutoStart(t, s, "AAA")
	for _, title := range []string{"a", "b", "c", "d"} {
		mustTask(t, s, "AAA", model.CreateTaskInput{Title: title, Status: ptr("Todo")})
	}
	a, b, c, d := mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), mustDisplayID(t, "AAA-3"), mustDisplayID(t, "AAA-4")
	link := func(pre, dep model.DisplayID) {
		t.Helper()
		if err := s.LinkTasks(t.Context(), "me", pre, dep, "blocks"); err != nil {
			t.Fatal(err)
		}
	}
	link(a, b)
	link(b, c)
	link(a, d)
	link(c, d) // d waits for two open prerequisites
	ids := func() string {
		t.Helper()
		cands, err := s.AutoStartCandidates(t.Context(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cands {
			out = append(out, c.DisplayID.String())
		}
		return fmt.Sprint(out)
	}
	if got := ids(); got != "[AAA-1]" {
		t.Fatalf("candidates = %q, want only the root AAA-1", got)
	}
	// A branch without a head SHA (a just started session) is not enough.
	if _, err := s.RecordBranch(t.Context(), "me", a, model.RecordBranchInput{Branch: "wa"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "[AAA-1]" {
		t.Fatalf("candidates = %q after a branch without SHA, want AAA-1", got)
	}
	if _, err := s.RecordBranch(t.Context(), "me", a, model.RecordBranchInput{Branch: "wa", HeadSHA: "abc1234"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "[AAA-1 AAA-2]" {
		t.Fatalf("candidates = %q once a has a tip, want AAA-1,AAA-2", got)
	}
	pre, err := s.Prerequisites(t.Context(), b)
	if err != nil || len(pre) != 1 || pre[0].DisplayID != "AAA-1" || pre[0].Branch != "wa" || pre[0].HeadSHA != "abc1234" || !pre[0].Open() {
		t.Fatalf("Prerequisites(b) = %+v, %v", pre, err)
	}
	// Done prerequisites stop constraining.
	for _, id := range []model.DisplayID{a, b, c} {
		if _, err := s.UpdateTask(t.Context(), "me", id, model.UpdateTaskInput{Status: ptr("Done")}); err != nil {
			t.Fatal(err)
		}
	}
	if got := ids(); got != "[AAA-4]" {
		t.Fatalf("candidates = %q once all prerequisites are done, want AAA-4", got)
	}
}

func TestAppendHostEventNumbersAfterSpoolAndRateLimit(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, claudeEvent(1, "assistant", `{"type":"assistant"}`))
	seqs := func() []int64 {
		evs, err := s.AgentEvents(t.Context(), a.ID, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, e := range evs {
			out = append(out, e.Seq)
		}
		return out
	}
	// Without a spool the event follows the stored ones.
	if err := s.AppendHostEvent(t.Context(), a.ID, "host/warning", []byte(`{}`), 0); err != nil {
		t.Fatal(err)
	}
	// A previous host left seq 3 to 5 in its spool: the event must come after.
	if err := s.AppendHostEvent(t.Context(), a.ID, "host/worktree", []byte(`{}`), 5); err != nil {
		t.Fatal(err)
	}
	// rate_limit_seq counts like the host's LastSeq.
	if _, err := s.DB().ExecContext(t.Context(), `UPDATE agent_sessions SET rate_limit_seq = 9 WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendHostEvent(t.Context(), a.ID, "host/warning", []byte(`{}`), 0); err != nil {
		t.Fatal(err)
	}
	if got, want := seqs(), []int64{1, 2, 6, 10}; !slices.Equal(got, want) {
		t.Errorf("seqs = %v, want %v", got, want)
	}
	info, err := s.AgentHostInfo(t.Context(), a.ID)
	if err != nil || info.LastSeq != 10 {
		t.Errorf("LastSeq = %+v, %v", info, err)
	}
	if err := s.AppendHostEvent(t.Context(), "missing", "host/warning", []byte(`{}`), 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing session = %v, want ErrNotFound", err)
	}
}

func TestFinishClearsStateDetail(t *testing.T) {
	t.Parallel()
	failWith := func(t *testing.T, s *Store, id string) {
		t.Helper()
		failed, detail := model.AgentFailed, "The agent process ended unexpectedly"
		if err := s.UpdateAgentSession(t.Context(), id, model.AgentSessionUpdate{State: &failed, StateDetail: &detail}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("UpdateAgentSession", func(t *testing.T) {
		t.Parallel()
		s := newTestStore(t)
		mustProject(t, s, "MOD")
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
		a := newSession(t, s, "MOD-1")
		failWith(t, s, a.ID)
		setState(t, s, a.ID, model.AgentFinished)
		if got := sessionState(t, s, a.ID).StateDetail; got != "" {
			t.Errorf("state_detail = %q, want empty", got)
		}
	})
	t.Run("RecordAgentFinish", func(t *testing.T) {
		t.Parallel()
		s := newTestStore(t)
		mustProject(t, s, "MOD")
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
		a := newSession(t, s, "MOD-1")
		failWith(t, s, a.ID)
		if _, err := s.RecordAgentFinish(t.Context(), "owner", mustDisplayID(t, "MOD-1"), "done", ""); err != nil {
			t.Fatal(err)
		}
		if got := sessionState(t, s, a.ID).StateDetail; got != "" {
			t.Errorf("state_detail = %q, want empty", got)
		}
	})
}

func TestAgentRateLimitSnapshot(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if rl := latestRateLimit(t, s); rl.FiveHour != nil {
		t.Fatalf("empty store has usage: %+v", rl)
	}
	info := json.RawMessage(`{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.3,"resetsAt":1793422800,"status":"allowed"}}}`)
	if err := s.StoreAgentRateLimitSnapshot(ctx, model.LocalRunnerID, "", info); err != nil {
		t.Fatal(err)
	}
	rl := latestRateLimit(t, s)
	if rl.FiveHour == nil || rl.FiveHour.Utilization != 0.3 || rl.SevenDay != nil || rl.ReceivedAt == nil {
		t.Fatalf("snapshot not read: %+v", rl)
	}
	if other, err := s.LatestAgentRateLimit(ctx, model.LocalRunnerID, model.AgentBackendCodex); err != nil || other.FiveHour != nil {
		t.Fatalf("codex must not see the claude snapshot: %+v %v", other, err)
	}
	// A session that reports later wins over the snapshot.
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	time.Sleep(2 * time.Millisecond)
	mustAppend(t, s, a.ID, claudeEvent(1, "rate_limit_event", rateLimit("allowed", 0.5, 0.6, 1793422800)))
	if rl := latestRateLimit(t, s); rl.FiveHour.Utilization != 0.5 {
		t.Errorf("newer session value lost: %+v", rl.FiveHour)
	}
	// And a newer snapshot wins over the session.
	time.Sleep(2 * time.Millisecond)
	if err := s.StoreAgentRateLimitSnapshot(ctx, model.LocalRunnerID, "claude", info); err != nil {
		t.Fatal(err)
	}
	if rl := latestRateLimit(t, s); rl.FiveHour.Utilization != 0.3 {
		t.Errorf("newer snapshot lost: %+v", rl.FiveHour)
	}
}
