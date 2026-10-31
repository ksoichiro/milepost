package stream

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture returns the first line of testdata/<name>.jsonl. The files are real
// lines captured from claude, except thinking_tokens, ui_status,
// task_started and rate_limit_rejected, which follow the recorded shapes.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSuffix(b, []byte("\n"))
}

func parse(t *testing.T, name string) Event {
	t.Helper()
	e, err := Parse(fixture(t, name))
	if err != nil {
		t.Fatalf("Parse(%s): %v", name, err)
	}
	return e
}

func TestParseCanUseTool(t *testing.T) {
	e := parse(t, "can_use_tool_ask")
	if e.ToolName != "AskUserQuestion" {
		t.Fatalf("ToolName = %q", e.ToolName)
	}
	if e.RequestID != "1866cf9c-e62f-4640-88eb-37a2199a8391" {
		t.Fatalf("RequestID = %q", e.RequestID)
	}
	if got := Kind(e); got != "control_request/can_use_tool" {
		t.Fatalf("Kind = %q", got)
	}
	if w := parse(t, "can_use_tool_write"); w.ToolName != "Write" {
		t.Fatalf("ToolName = %q", w.ToolName)
	}
}

func TestParseStateChanged(t *testing.T) {
	for _, st := range []string{"running", "requires_action", "idle"} {
		e := parse(t, "state_"+st)
		if e.State != st {
			t.Fatalf("State = %q, want %q", e.State, st)
		}
		if got := Kind(e); got != "system/session_state_changed" {
			t.Fatalf("Kind = %q", got)
		}
	}
}

func TestParseKindAndErrors(t *testing.T) {
	cases := map[string]string{
		"init":               "system/init",
		"assistant_tool_use": "assistant",
		"tool_result":        "user",
		"result_success":     "result/success",
		"result_error":       "result/error_during_execution",
		"rate_limit_allowed": "rate_limit_event",
	}
	for name, want := range cases {
		if got := Kind(parse(t, name)); got != want {
			t.Errorf("Kind(%s) = %q, want %q", name, got, want)
		}
	}
	if _, err := Parse([]byte("not json")); err == nil {
		t.Fatal("want error for invalid JSON")
	}
	if _, err := Parse([]byte(`{"subtype":"x"}`)); err == nil {
		t.Fatal("want error for a line without type")
	}
}

func TestKeep(t *testing.T) {
	kept := []string{
		"init", "assistant_tool_use", "tool_result", "result_success", "result_error",
		"state_running", "state_requires_action", "state_idle",
		"can_use_tool_write", "can_use_tool_ask", "task_started", "rate_limit_rejected", "rate_limit_allowed",
	}
	for _, name := range kept {
		if !Keep(parse(t, name)) {
			t.Errorf("Keep(%s) = false, want true", name)
		}
	}
	dropped := []string{"thinking_tokens", "ui_status"}
	for _, name := range dropped {
		if Keep(parse(t, name)) {
			t.Errorf("Keep(%s) = true, want false", name)
		}
	}
	for _, line := range []string{
		`{"type":"brand_new"}`,
		`{"type":"control_response","response":{"subtype":"success"}}`,
		`{"type":"system","subtype":"permission_check_status","status":"checking"}`,
		`{"type":"rate_limit_event"}`,
	} {
		e, err := Parse([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		if !Keep(e) {
			t.Errorf("Keep(%s) = false, want true", line)
		}
	}
}

func longToolResult(t *testing.T, content any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role": "user",
			"content": []any{map[string]any{
				"type": "tool_result", "tool_use_id": "toolu_1", "content": content,
			}},
		},
		"session_id": "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func toolResultContent(t *testing.T, line []byte) any {
	t.Helper()
	var m struct {
		Message struct {
			Content []map[string]any `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	return m.Message.Content[0]["content"]
}

func TestTruncateLongToolResult(t *testing.T) {
	big := strings.Repeat("abcdefghij", 5<<20/10)
	out := Truncate(longToolResult(t, big))
	if len(out) >= 40<<10 {
		t.Fatalf("len = %d, want < 40 KiB", len(out))
	}
	got, ok := toolResultContent(t, out).(string)
	if !ok {
		t.Fatal("content is not a string")
	}
	if !strings.HasPrefix(got, big[:16<<10]) {
		t.Fatal("does not start with the first 16 KiB")
	}
	if !strings.HasSuffix(got, big[len(big)-16<<10:]) {
		t.Fatal("does not end with the last 16 KiB")
	}
	want := "\n[... " + "5210112" + " bytes omitted ...]\n"
	if !strings.Contains(got, want) {
		t.Fatalf("marker %q missing", want)
	}
}

func TestTruncateBlockArrayAndText(t *testing.T) {
	big := strings.Repeat("x", 100<<10)
	out := Truncate(longToolResult(t, []any{map[string]any{"type": "text", "text": big}}))
	blocks := toolResultContent(t, out).([]any)
	if s := blocks[0].(map[string]any)["text"].(string); !strings.Contains(s, "bytes omitted") {
		t.Fatal("nested text block not truncated")
	}

	line, _ := json.Marshal(map[string]any{
		"type": "assistant",
		"message": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": big},
			map[string]any{"type": "thinking", "thinking": big},
		}},
	})
	var m struct {
		Message struct {
			Content []map[string]any `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(Truncate(line), &m); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Message.Content[0]["text"].(string), "bytes omitted") {
		t.Fatal("assistant text not truncated")
	}
	if m.Message.Content[1]["thinking"].(string) != big {
		t.Fatal("thinking block must stay as it is")
	}

	userLine, _ := json.Marshal(map[string]any{
		"type": "user", "message": map[string]any{"role": "user", "content": big},
	})
	if !bytes.Contains(Truncate(userLine), []byte("bytes omitted")) {
		t.Fatal("string content not truncated")
	}
}

func TestTruncateKeepsUTF8Valid(t *testing.T) {
	big := strings.Repeat("あ", 40<<10)
	out := Truncate(longToolResult(t, big))
	got := toolResultContent(t, out).(string)
	if strings.ContainsRune(got, '�') {
		t.Fatal("cut inside a multi-byte rune")
	}
}

func TestTruncateLeavesShortLine(t *testing.T) {
	for _, name := range []string{"init", "assistant_tool_use", "tool_result", "result_success"} {
		line := fixture(t, name)
		if out := Truncate(line); !bytes.Equal(out, line) {
			t.Errorf("%s changed", name)
		}
	}
	notJSON := []byte("not json")
	if !bytes.Equal(Truncate(notJSON), notJSON) {
		t.Fatal("non-JSON line changed")
	}
}

func TestUserMessage(t *testing.T) {
	got := string(UserMessage(`say "hi" <b>`))
	want := `{"type":"user","message":{"role":"user","content":"say \"hi\" <b>"}}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestControlResponseAllow(t *testing.T) {
	got := string(ControlResponse("r1", Answer{Behavior: "allow", UpdatedInput: json.RawMessage(`{"file_path":"/tmp/x"}`)}))
	want := `{"type":"control_response","response":{"subtype":"success","request_id":"r1","response":{"behavior":"allow","updatedInput":{"file_path":"/tmp/x"}}}}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestControlResponseDeny(t *testing.T) {
	got := string(ControlResponse("r2", Answer{Behavior: "deny", Message: "not now"}))
	want := `{"type":"control_response","response":{"subtype":"success","request_id":"r2","response":{"behavior":"deny","message":"not now"}}}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestInterruptShape(t *testing.T) {
	got := string(Interrupt("int-1"))
	want := `{"type":"control_request","request_id":"int-1","request":{"subtype":"interrupt"}}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestTruncateToolUseResultCopy(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal(fixture(t, "tool_result"), &m); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("0123456789", 5<<20/10)
	m["message"].(map[string]any)["content"].([]any)[0].(map[string]any)["content"] = big
	m["tool_use_result"].(map[string]any)["content"] = big
	line, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	out := Truncate(line)
	// Two copies at 32 KiB each, so the 40 KiB bound of a single copy
	// becomes 72 KiB here.
	if len(out) >= 72<<10 {
		t.Fatalf("len = %d, want < 72 KiB", len(out))
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	inMessage := got["message"].(map[string]any)["content"].([]any)[0].(map[string]any)["content"].(string)
	inResult := got["tool_use_result"].(map[string]any)["content"].(string)
	for name, s := range map[string]string{"message": inMessage, "tool_use_result": inResult} {
		if !strings.Contains(s, "bytes omitted") {
			t.Errorf("%s copy has no marker", name)
		}
	}
}

func TestTruncateKeepsLargeNumbers(t *testing.T) {
	big := strings.Repeat("x", 100<<10)
	line := []byte(`{"type":"user","n":9007199254740993,"message":{"role":"user","content":"` + big + `"}}`)
	out := Truncate(line)
	if bytes.Equal(out, line) {
		t.Fatal("line was not truncated")
	}
	if !bytes.Contains(out, []byte(`"n":9007199254740993`)) {
		t.Fatalf("number changed: %.80s", out)
	}
}

func TestControlResponseEmptyInput(t *testing.T) {
	got := string(ControlResponse("r3", Answer{Behavior: "allow"}))
	want := `{"type":"control_response","response":{"subtype":"success","request_id":"r3","response":{"behavior":"allow","updatedInput":{}}}}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
