package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func longText(n int) string { return strings.Repeat("x", n) }

func retentionEvents() []model.AgentEvent {
	long := longText(2000)
	return []model.AgentEvent{
		{Seq: 1, Source: "owner", Type: "owner", Payload: []byte(`{"text":"` + long + `"}`)},
		claudeEvent(2, "assistant", `{"type":"assistant","uuid":"u1","parent_tool_use_id":null,"message":{"content":[`+
			`{"type":"text","text":"`+long+`"},{"type":"text","text":"short"},`+
			`{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"/a","content":"`+long+`"}}]}}`),
		claudeEvent(3, "user", `{"type":"user","uuid":"u2","message":{"content":[`+
			`{"type":"tool_result","tool_use_id":"t1","is_error":false,"content":"`+long+`"}]},`+
			`"tool_use_result":{"content":"`+long+`"}}`),
		{Seq: 4, Source: "host", Type: "host/shell", Payload: []byte(`{"command":"ls","output":"` + long + `","exit_code":0}`)},
	}
}

func setLastActivity(t *testing.T, s *Store, id string, at time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE agent_sessions SET finished_at = ?, updated_at = ? WHERE id = ?`, formatTime(at), formatTime(at), id); err != nil {
		t.Fatal(err)
	}
}

func payloadOf(t *testing.T, s *Store, id string, seq int64) string {
	t.Helper()
	evs, err := s.AgentEventsRange(t.Context(), id, model.AgentEventRange{After: seq - 1, Limit: 1})
	if err != nil || len(evs) != 1 {
		t.Fatalf("event %d: %v %v", seq, evs, err)
	}
	return string(evs[0].Payload)
}

func TestOmitOldAgentEvents(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	mustAppend(t, s, a.ID, retentionEvents()...)
	setState(t, s, a.ID, model.AgentFinished)
	now := time.Now()
	retention := 90 * 24 * time.Hour
	setLastActivity(t, s, a.ID, now.Add(-91*24*time.Hour))

	res, err := s.OmitOldAgentEvents(t.Context(), now, retention)
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 1 || res.Events != 3 || res.FreedBytes < 3*1900 {
		t.Errorf("result = %+v", res)
	}
	// The owner's own words are never touched.
	if p := payloadOf(t, s, a.ID, 1); !strings.Contains(p, longText(2000)) {
		t.Error("owner event was changed")
	}
	var asst struct {
		UUID    string `json:"uuid"`
		Message struct {
			Content []map[string]any `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(payloadOf(t, s, a.ID, 2)), &asst); err != nil {
		t.Fatal(err)
	}
	c := asst.Message.Content
	if asst.UUID != "u1" || c[0]["text"] != OmittedNote || c[1]["text"] != "short" ||
		c[2]["name"] != "Write" || c[2]["id"] != "t1" ||
		c[2]["input"].(map[string]any)["file_path"] != "/a" || c[2]["input"].(map[string]any)["content"] != OmittedNote {
		t.Errorf("assistant = %+v", asst)
	}
	user := payloadOf(t, s, a.ID, 3)
	if strings.Contains(user, "xxxx") || !strings.Contains(user, `"tool_use_id":"t1"`) || !strings.Contains(user, `"is_error":false`) ||
		!strings.Contains(user, `"content":"`+OmittedNote+`"`) {
		t.Errorf("user = %s", user)
	}
	if p := payloadOf(t, s, a.ID, 4); strings.Contains(p, "xxxx") || !strings.Contains(p, `"command":"ls"`) {
		t.Errorf("shell = %s", p)
	}

	// A second run finds nothing to do.
	res, err = s.OmitOldAgentEvents(t.Context(), now.Add(time.Hour), retention)
	if err != nil || res != (OmitResult{}) {
		t.Errorf("second run = %+v, %v", res, err)
	}

	// Resumed and ended again: new long text is omitted after the retention.
	mustAppend(t, s, a.ID, claudeEvent(5, "assistant", `{"type":"assistant","message":{"content":[{"type":"text","text":"`+longText(900)+`"}]}}`))
	setLastActivity(t, s, a.ID, now.Add(time.Minute))
	if res, err = s.OmitOldAgentEvents(t.Context(), now.Add(200*24*time.Hour), retention); err != nil || res.Sessions != 1 || res.Events != 1 {
		t.Errorf("after resume = %+v, %v", res, err)
	}
}

func TestOmitOldAgentEventsLeavesOthers(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for range 4 {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	}
	now := time.Now()
	old := now.Add(-100 * 24 * time.Hour)
	retention := 90 * 24 * time.Hour

	live := newSession(t, s, "MOD-1")
	mustAppend(t, s, live.ID, retentionEvents()...)
	setState(t, s, live.ID, model.AgentRunning)
	setLastActivity(t, s, live.ID, old)

	recent := newSession(t, s, "MOD-2")
	mustAppend(t, s, recent.ID, retentionEvents()...)
	setState(t, s, recent.ID, model.AgentStopped)
	setLastActivity(t, s, recent.ID, now.Add(-89*24*time.Hour))

	off := newSession(t, s, "MOD-3")
	mustAppend(t, s, off.ID, retentionEvents()...)
	setState(t, s, off.ID, model.AgentFailed)
	setLastActivity(t, s, off.ID, old)

	res, err := s.OmitOldAgentEvents(t.Context(), now, retention)
	if err != nil || res.Sessions != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	for _, id := range []string{live.ID, recent.ID} {
		if p := payloadOf(t, s, id, 3); !strings.Contains(p, longText(2000)) {
			t.Errorf("session %s was changed", id)
		}
	}
	// Retention 0 turns the rule off.
	other := newSession(t, s, "MOD-4")
	mustAppend(t, s, other.ID, retentionEvents()...)
	setState(t, s, other.ID, model.AgentFinished)
	setLastActivity(t, s, other.ID, old)
	if res, err := s.OmitOldAgentEvents(t.Context(), now, 0); err != nil || res != (OmitResult{}) {
		t.Errorf("retention 0 = %+v, %v", res, err)
	}
}

func TestOmitKeepsReaders(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	long := longText(2000)
	mustAppend(t, s, a.ID,
		claudeEvent(1, "assistant", `{"type":"assistant","uuid":"u1","message":{"content":[{"type":"text","text":"`+long+`"}]}}`),
		claudeEvent(2, "control_request/can_use_tool", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}`),
		claudeEvent(3, "user", `{"type":"user","uuid":"u2","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"`+long+`"}]}}`),
	)
	setState(t, s, a.ID, model.AgentFinished)
	before := sessionState(t, s, a.ID)
	setLastActivity(t, s, a.ID, time.Now().Add(-200*24*time.Hour))
	if _, err := s.OmitOldAgentEvents(t.Context(), time.Now(), 90*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	after := sessionState(t, s, a.ID)
	if after.State != before.State || after.Attention != before.Attention {
		t.Errorf("session changed: %+v -> %+v", before, after)
	}
	var tool string
	if err := s.db.QueryRow(`SELECT json_extract(payload, '$.request.tool_name') FROM agent_events WHERE session_id = ? AND seq = 2`, a.ID).Scan(&tool); err != nil || tool != "Bash" {
		t.Errorf("tool_name = %q, %v", tool, err)
	}
	var uuid string
	if err := s.db.QueryRow(`SELECT json_extract(payload, '$.uuid') FROM agent_events WHERE session_id = ? AND seq = 3`, a.ID).Scan(&uuid); err != nil || uuid != "u2" {
		t.Errorf("uuid = %q, %v", uuid, err)
	}
}

func TestAgentEventsRetentionSetting(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if n, err := s.AgentEventsRetentionDays(t.Context()); err != nil || n != model.DefaultAgentEventsRetentionDays {
		t.Fatalf("default = %d, %v", n, err)
	}
	if err := s.SetAgentEventsRetentionDays(t.Context(), "owner", 30); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.AgentEventsRetentionDays(t.Context()); n != 30 {
		t.Errorf("stored = %d", n)
	}
	if err := s.SetAgentEventsRetentionDays(t.Context(), "owner", 0); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.AgentEventsRetentionDays(t.Context()); n != 0 {
		t.Errorf("zero = %d", n)
	}
	for _, bad := range []int{-1, model.MaxAgentEventsRetentionDays + 1} {
		if err := s.SetAgentEventsRetentionDays(t.Context(), "owner", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d: err = %v", bad, err)
		}
	}
}
