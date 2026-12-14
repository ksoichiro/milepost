package stream

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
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

// An empty deny message makes Claude Code send an is_error tool_result with
// empty content, which the API rejects with a 400 on every later turn.
func TestControlResponseDenyWithoutMessage(t *testing.T) {
	for _, msg := range []string{"", "  \n"} {
		got := string(ControlResponse("r4", Answer{Behavior: "deny", Message: msg}))
		want := `{"type":"control_response","response":{"subtype":"success","request_id":"r4","response":{"behavior":"deny","message":"` + DefaultDenyMessage + `"}}}`
		if got != want {
			t.Fatalf("message %q:\ngot %s\nwant %s", msg, got, want)
		}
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

func TestUserMessageWithImagesShape(t *testing.T) {
	refs := []ImageRef{{"a1", "image/png"}, {"b2", "image/jpeg"}}
	got := string(UserMessageWithImages("look", refs))
	want := `{"type":"user","message":{"role":"user","content":[` +
		`{"type":"text","text":"look"},` +
		`{"type":"image","source":{"type":"milepost_ref","id":"a1","media_type":"image/png"}},` +
		`{"type":"image","source":{"type":"milepost_ref","id":"b2","media_type":"image/jpeg"}}]}}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	got = string(UserMessageWithImages("", refs[:1]))
	want = `{"type":"user","message":{"role":"user","content":[` +
		`{"type":"image","source":{"type":"milepost_ref","id":"a1","media_type":"image/png"}}]}}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestUserMessageTextOnlyUnchanged(t *testing.T) {
	got := string(UserMessage("hi"))
	want := `{"type":"user","message":{"role":"user","content":"hi"}}`
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestRefIDs(t *testing.T) {
	line := UserMessageWithImages("x", []ImageRef{{"a1", "image/png"}, {"b2", "image/png"}})
	ids := RefIDs(line)
	if len(ids) != 2 || ids[0] != "a1" || ids[1] != "b2" {
		t.Fatalf("ids = %v", ids)
	}
	if ids := RefIDs(UserMessage("plain")); len(ids) != 0 {
		t.Fatalf("plain ids = %v", ids)
	}
}

func TestInlineImagesRoundTrip(t *testing.T) {
	line := UserMessageWithImages("look", []ImageRef{{"a1", "image/png"}, {"b2", "image/jpeg"}})
	data := map[string][]byte{"a1": []byte("PNGDATA"), "b2": []byte("JPGDATA")}
	inlined, err := InlineImages(line, func(id string) ([]byte, string, error) {
		mt := "image/png"
		if id == "b2" {
			mt = "image/jpeg"
		}
		return data[id], mt, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(inlined), base64.StdEncoding.EncodeToString([]byte("PNGDATA"))) ||
		strings.Contains(string(inlined), "milepost_ref") {
		t.Fatalf("not inlined: %s", inlined)
	}
	back := ExtractImages(inlined, func(d []byte) (ImageRef, error) {
		for id, v := range data {
			if bytes.Equal(v, d) {
				mt := "image/png"
				if id == "b2" {
					mt = "image/jpeg"
				}
				return ImageRef{id, mt}, nil
			}
		}
		return ImageRef{}, errors.New("unknown data")
	})
	if !bytes.Equal(back, line) {
		t.Fatalf("round trip:\ngot  %s\nwant %s", back, line)
	}
}

func TestInlineImagesLoadError(t *testing.T) {
	line := UserMessageWithImages("", []ImageRef{{"a1", "image/png"}})
	boom := errors.New("boom")
	_, err := InlineImages(line, func(string) ([]byte, string, error) { return nil, "", boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestExtractImagesSaveFailureDropsBlock(t *testing.T) {
	line := []byte(`{"type":"user","message":{"role":"user","content":[` +
		`{"type":"text","text":"hi"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"UE5H"}}]}}`)
	out := ExtractImages(line, func([]byte) (ImageRef, error) { return ImageRef{}, errors.New("disk full") })
	if !json.Valid(out) {
		t.Fatalf("invalid JSON: %s", out)
	}
	want := `{"type":"user","message":{"role":"user","content":[` +
		`{"type":"text","text":"hi"},{"type":"text","text":"[image dropped]"}]}}`
	if string(out) != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}

func TestExtractImagesNestedInToolResult(t *testing.T) {
	line := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"UE5H"}}]}]}}`)
	out := ExtractImages(line, func([]byte) (ImageRef, error) { return ImageRef{"z9", "image/png"}, nil })
	if strings.Contains(string(out), "base64") || !strings.Contains(string(out), `"id":"z9"`) {
		t.Fatalf("not extracted: %s", out)
	}
	if !json.Valid(out) {
		t.Fatalf("invalid JSON: %s", out)
	}
}

func TestExtractImagesLeavesPlainLinesAlone(t *testing.T) {
	for _, line := range [][]byte{
		UserMessage("plain"),
		[]byte(`{"type":"assistant", "message":{"content":[{"type":"text","text":"image"}]}}`),
		[]byte(`not json`),
	} {
		out := ExtractImages(line, func([]byte) (ImageRef, error) { t.Fatal("save called"); return ImageRef{}, nil })
		if !bytes.Equal(out, line) {
			t.Fatalf("changed %s to %s", line, out)
		}
	}
}

func TestExtractThenTruncateStaysValidJSON(t *testing.T) {
	big := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xAB}, 1<<20))
	line := []byte(`{"type":"user","message":{"role":"user","content":[` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + big + `"}}]}}`)
	out := Truncate(ExtractImages(line, func([]byte) (ImageRef, error) { return ImageRef{"q", "image/png"}, nil }))
	if !json.Valid(out) {
		t.Fatalf("invalid JSON")
	}
	if len(out) > truncateOver || strings.Contains(string(out), "omitted") {
		t.Fatalf("image data reached Truncate: %d bytes", len(out))
	}
}

const pngB64 = "UE5H"

func extractAs(id string) func([]byte) (ImageRef, error) {
	return func([]byte) (ImageRef, error) { return ImageRef{id, "image/png"}, nil }
}

func TestExtractImagesLineShapes(t *testing.T) {
	img := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngB64 + `"}}`
	ref := `{"type":"image","source":{"type":"milepost_ref","id":"z9","media_type":"image/png"}}`
	cases := []struct{ name, line, want string }{
		{"string content", `{"type":"user","message":{"role":"user","content":"hi"}}`, ""},
		{"no content", `{"type":"user","message":{"role":"user"}}`, ""},
		{"not a user line", `{"type":"assistant","message":{"role":"assistant","content":[` + img + `]}}`,
			`{"type":"assistant","message":{"role":"assistant","content":[` + ref + `]}}`},
		{"two images", `{"type":"user","message":{"content":[` + img + `,{"type":"text","text":"x"},` + img + `]}}`,
			`{"type":"user","message":{"content":[` + ref + `,{"type":"text","text":"x"},` + ref + `]}}`},
		{"already a reference", `{"type":"user","message":{"content":[` + ref + `]}}`, ""},
		{"unknown fields", `{"type":"user","extra":{"a":[1,2]},"message":{"role":"user","id":"m1","content":[` +
			`{"type":"image","cache_control":{"type":"ephemeral"},"source":{"type":"base64","media_type":"image/png","data":"` + pngB64 + `"}}]},"uuid":"u1"}`,
			`{"type":"user","extra":{"a":[1,2]},"message":{"role":"user","id":"m1","content":[` + ref + `]},"uuid":"u1"}`},
	}
	for _, c := range cases {
		want := c.want
		if want == "" {
			want = c.line
		}
		out := ExtractImages([]byte(c.line), extractAs("z9"))
		if string(out) != want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.name, out, want)
		}
		if !json.Valid(out) {
			t.Errorf("%s: invalid JSON %s", c.name, out)
		}
	}
}

// The same bytes as message.content appear earlier in the line. Only the real
// message.content may be replaced.
func TestExtractImagesIgnoresEarlierIdenticalContent(t *testing.T) {
	content := `[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngB64 + `"}}]`
	line := `{"type":"user","echo":{"content":` + content + `},"message":{"role":"user","content":` + content + `}}`
	out := string(ExtractImages([]byte(line), extractAs("z9")))
	want := `{"type":"user","echo":{"content":` + content + `},"message":{"role":"user","content":` +
		`[{"type":"image","source":{"type":"milepost_ref","id":"z9","media_type":"image/png"}}]}}`
	if out != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}

func TestResponseRequestID(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ line, want string }{
		"control_response": {string(ControlResponse("r1", Answer{Behavior: "allow"})), "r1"},
		"user message":     {string(UserMessage("hi")), ""},
		"malformed":        {`{`, ""},
		"no request_id":    {`{"type":"control_response","response":{}}`, ""},
	} {
		if got := ResponseRequestID([]byte(tc.line)); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestPrependText(t *testing.T) {
	t.Parallel()
	plain, err := PrependText(UserMessage("hi"), "notes\n")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plain, []byte(`"content":"notes\nhi"`)) {
		t.Errorf("plain = %s", plain)
	}
	img, err := PrependText(UserMessageWithImages("hi", []ImageRef{{"a.png", "image/png"}}), "notes")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(img, []byte(`"content":[{"type":"text","text":"notes"},{"type":"text","text":"hi"}`)) {
		t.Errorf("with images = %s", img)
	}
	if _, err := PrependText([]byte(`{"type":"user"}`), "x"); err == nil {
		t.Error("a line without a message was accepted")
	}
}
