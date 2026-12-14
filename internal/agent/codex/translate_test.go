package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func decode(t *testing.T, lines [][]byte) []map[string]any {
	t.Helper()
	var ms []map[string]any
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal(l, &m); err != nil {
			t.Fatalf("bad json %s: %v", l, err)
		}
		ms = append(ms, m)
	}
	return ms
}

// readyTranslator runs the handshake against canned answers.
func readyTranslator(t *testing.T, opt Options) *translator {
	t.Helper()
	tr := newTranslator(opt)
	tr.start()
	tr.fromServer([]byte(`{"id":1,"result":{}}`))
	tr.fromServer([]byte(`{"id":2,"result":{"thread":{"id":"th1"},"model":"gpt-x","cwd":"/w"}}`))
	return tr
}

func TestHandshakeAndInit(t *testing.T) {
	tr := newTranslator(Options{Cwd: "/w", DeveloperInstructions: "be brief"})
	_, send := tr.start()
	m := decode(t, send)
	if m[0]["method"] != "initialize" || m[0]["params"].(map[string]any)["clientInfo"].(map[string]any)["name"] != "milepost" {
		t.Fatalf("initialize: %v", m)
	}
	out, send := tr.fromServer([]byte(`{"id":1,"result":{}}`))
	m = decode(t, send)
	if len(out) != 0 || m[0]["method"] != "initialized" || m[1]["method"] != "thread/start" {
		t.Fatalf("after initialize: %v", m)
	}
	p := m[1]["params"].(map[string]any)
	if p["sandbox"] != "workspace-write" || p["approvalPolicy"] != "on-request" || p["cwd"] != "/w" || p["developerInstructions"] != "be brief" {
		t.Fatalf("thread params: %v", p)
	}
	out, _ = tr.fromServer([]byte(`{"id":2,"result":{"thread":{"id":"th1"},"model":"gpt-x","cwd":"/w"}}`))
	got := decode(t, out)[0]
	if got["type"] != "system" || got["subtype"] != "init" || got["session_id"] != "th1" || got["model"] != "gpt-x" {
		t.Fatalf("init line: %v", got)
	}
}

func TestModeSettings(t *testing.T) {
	cases := []struct {
		name     string
		opt      Options
		sandbox  string
		approval string
		reviewer any
	}{
		{"default", Options{}, "workspace-write", "on-request", nil},
		{"read-only", Options{Mode: "read-only"}, "read-only", "on-request", nil},
		{"auto-review", Options{Mode: "auto-review"}, "workspace-write", "on-request", "auto_review"},
		{"full-access", Options{Mode: "full-access"}, "danger-full-access", "never", nil},
		{"ask chat", Options{Mode: "full-access", ReadOnlyChat: true}, "read-only", "never", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := newTranslator(c.opt)
			p := tr.threadSettings()
			if p["sandbox"] != c.sandbox || p["approvalPolicy"] != c.approval {
				t.Fatalf("got %v", p)
			}
			if r, ok := p["approvalsReviewer"]; c.reviewer == nil && ok || c.reviewer != nil && r != c.reviewer {
				t.Fatalf("reviewer %v", p)
			}
		})
	}
}

func TestResumeUsesThreadResume(t *testing.T) {
	tr := newTranslator(Options{Resume: true, ThreadID: "old"})
	tr.start()
	_, send := tr.fromServer([]byte(`{"id":1,"result":{}}`))
	m := decode(t, send)
	if m[1]["method"] != "thread/resume" || m[1]["params"].(map[string]any)["threadId"] != "old" {
		t.Fatalf("got %v", m)
	}
}

func TestUserInput(t *testing.T) {
	cases := map[string]string{
		`"hi"`: `[{"text":"hi","text_elements":[],"type":"text"}]`,
		`[{"type":"text","text":"a"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUJD"}}]`: `[{"text":"a","text_elements":[],"type":"text"},{"type":"image","url":"data:image/png;base64,QUJD"}]`,
	}
	for in, want := range cases {
		if got := string(marshal(userInput(json.RawMessage(in)))); got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestUserMessageStartsTurnThenSteers(t *testing.T) {
	tr := readyTranslator(t, Options{Effort: "high"})
	out, send := tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	o, s := decode(t, out), decode(t, send)
	if o[0]["type"] != "user" || o[0]["isReplay"] != true {
		t.Fatalf("replay: %v", o)
	}
	p := s[0]["params"].(map[string]any)
	if s[0]["method"] != "turn/start" || p["threadId"] != "th1" || p["effort"] != "high" {
		t.Fatalf("turn/start: %v", s)
	}
	// While the id is unknown a second message waits.
	out, send = tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"more"}}`))
	if len(out) != 0 || len(send) != 0 {
		t.Fatalf("expected queued, got %s %s", out, send)
	}
	// The turn id arrives: the queued message steers it.
	_, send = tr.fromServer([]byte(`{"id":3,"result":{"turn":{"id":"tu1","status":"inProgress","items":[]}}}`))
	s = decode(t, send)
	if len(s) != 1 || s[0]["method"] != "turn/steer" || s[0]["params"].(map[string]any)["expectedTurnId"] != "tu1" {
		t.Fatalf("steer: %v", s)
	}
}

func TestSteerFailureQueuesForNextTurn(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"id":3,"result":{"turn":{"id":"tu1","items":[],"status":"inProgress"}}}`))
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"x"}}`))
	tr.fromServer([]byte(`{"id":4,"error":{"code":-32600,"message":"not steerable"}}`))
	_, send := tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu1","status":"completed","items":[]}}}`))
	s := decode(t, send)
	if len(s) != 1 || s[0]["method"] != "turn/start" {
		t.Fatalf("expected the queued message to start a turn, got %v", s)
	}
}

func TestItemMapping(t *testing.T) {
	tr := readyTranslator(t, Options{})
	feed := func(method, item string) []map[string]any {
		out, _ := tr.fromServer([]byte(`{"method":"` + method + `","params":{"threadId":"th1","turnId":"tu1","item":` + item + `}}`))
		return decode(t, out)
	}
	cases := []struct {
		name, method, item string
		check              func(t *testing.T, got []map[string]any)
	}{
		{"agent text", "item/completed", `{"id":"a","type":"agentMessage","text":"hello"}`, func(t *testing.T, g []map[string]any) {
			c := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if g[0]["type"] != "assistant" || c["type"] != "text" || c["text"] != "hello" {
				t.Fatalf("%v", g)
			}
		}},
		{"agent started ignored", "item/started", `{"id":"a","type":"agentMessage","text":""}`, func(t *testing.T, g []map[string]any) {
			if len(g) != 0 {
				t.Fatalf("%v", g)
			}
		}},
		{"empty reasoning dropped", "item/completed", `{"id":"r","type":"reasoning","summary":[],"content":[]}`, func(t *testing.T, g []map[string]any) {
			if len(g) != 0 {
				t.Fatalf("%v", g)
			}
		}},
		{"reasoning", "item/completed", `{"id":"r","type":"reasoning","summary":["thinking hard"]}`, func(t *testing.T, g []map[string]any) {
			c := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if c["type"] != "thinking" || c["thinking"] != "thinking hard" {
				t.Fatalf("%v", g)
			}
		}},
		{"command start", "item/started", `{"id":"c1","type":"commandExecution","command":"ls","cwd":"/w","status":"inProgress","commandActions":[]}`, func(t *testing.T, g []map[string]any) {
			c := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if c["type"] != "tool_use" || c["name"] != "Bash" || c["id"] != "c1" || c["input"].(map[string]any)["command"] != "ls" {
				t.Fatalf("%v", g)
			}
		}},
		{"command done", "item/completed", `{"id":"c1","type":"commandExecution","command":"ls","cwd":"/w","status":"failed","exitCode":2,"aggregatedOutput":"boom","commandActions":[]}`, func(t *testing.T, g []map[string]any) {
			if len(g) != 1 {
				t.Fatalf("tool_use must not repeat: %v", g)
			}
			c := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if g[0]["type"] != "user" || c["type"] != "tool_result" || c["tool_use_id"] != "c1" || c["content"] != "boom" || c["is_error"] != true {
				t.Fatalf("%v", g)
			}
		}},
		{"file change without start", "item/completed", `{"id":"f1","type":"fileChange","status":"completed","changes":[{"path":"a.go","kind":{"type":"update"},"diff":"x"}]}`, func(t *testing.T, g []map[string]any) {
			if len(g) != 2 {
				t.Fatalf("want tool_use and tool_result: %v", g)
			}
			use := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			res := g[1]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if use["name"] != "Edit" || use["input"].(map[string]any)["file_path"] != "a.go" || res["content"] != "update a.go" || res["is_error"] != false {
				t.Fatalf("%v", g)
			}
		}},
		{"mcp", "item/completed", `{"id":"m1","type":"mcpToolCall","server":"fuda","tool":"get_task","status":"completed","arguments":{"id":"X-1"},"result":{"content":[{"type":"text","text":"done"}]}}`, func(t *testing.T, g []map[string]any) {
			use := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			res := g[1]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if use["name"] != "mcp__fuda__get_task" || res["content"] != "done" {
				t.Fatalf("%v", g)
			}
		}},
		{"web search", "item/started", `{"id":"w1","type":"webSearch","query":"go"}`, func(t *testing.T, g []map[string]any) {
			use := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
			if use["name"] != "WebSearch" {
				t.Fatalf("%v", g)
			}
		}},
		{"unknown item", "item/completed", `{"id":"z","type":"somethingNew","extra":1}`, func(t *testing.T, g []map[string]any) {
			if len(g) != 0 {
				t.Fatalf("%v", g)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.check(t, feed(c.method, c.item)) })
	}
}

func TestIgnoresUnknownAndMalformed(t *testing.T) {
	var logged []string
	tr := readyTranslator(t, Options{Logf: func(f string, a ...any) { logged = append(logged, f) }})
	for _, l := range []string{
		`{"method":"item/agentMessage/delta","params":{"delta":"x"}}`,
		`{"method":"brand/new","params":{"x":1}}`,
		`{"method":"thread/tokenUsage/updated","params":{}}`,
		`not json`,
	} {
		if out, send := tr.fromServer([]byte(l)); len(out)+len(send) != 0 {
			t.Fatalf("%s produced output", l)
		}
	}
	if len(logged) != 1 {
		t.Fatalf("malformed line should be logged once: %v", logged)
	}
}

func TestTokenUsageUpdateMapsContextUsage(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"th1","turn":{"id":"tu1","status":"inProgress","items":[]}}}`))
	out, _ := tr.fromServer([]byte(`{"method":"thread/tokenUsage/updated","params":{"threadId":"th1","turnId":"tu1","tokenUsage":{"total":{"totalTokens":123949,"inputTokens":50000,"cachedInputTokens":70000,"cacheWriteInputTokens":3949,"outputTokens":0,"reasoningOutputTokens":0},"last":{"totalTokens":60000,"inputTokens":20000,"cachedInputTokens":30000,"cacheWriteInputTokens":1000,"outputTokens":0,"reasoningOutputTokens":0},"modelContextWindow":200000}}}`))
	got := decode(t, out)
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	message := got[0]["message"].(map[string]any)
	if got[0]["type"] != "assistant" || message["model"] != "gpt-x" {
		t.Fatalf("assistant: %v", got)
	}
	usage := message["usage"].(map[string]any)
	// The meter shows the size of the last API call, not the thread total.
	if usage["input_tokens"] != float64(20000) || usage["cache_read_input_tokens"] != float64(30000) || usage["cache_creation_input_tokens"] != float64(1000) {
		t.Fatalf("usage: %v", usage)
	}

	out, _ = tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu1","status":"completed","items":[]}}}`))
	got = decode(t, out)
	modelUsage := got[0]["modelUsage"].(map[string]any)
	window := modelUsage["gpt-x"].(map[string]any)["contextWindow"]
	if got[0]["type"] != "result" || window != float64(200000) {
		t.Fatalf("result: %v", got)
	}
}

func TestTokenUsageUpdateDoesNotAccumulateAcrossTurns(t *testing.T) {
	tr := readyTranslator(t, Options{})
	for i, total := range []int64{100000, 5000000, 18000000} {
		turn := fmt.Sprintf("tu%d", i)
		tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
		tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"th1","turn":{"id":"` + turn + `","status":"inProgress","items":[]}}}`))
		note := fmt.Sprintf(`{"method":"thread/tokenUsage/updated","params":{"threadId":"th1","tokenUsage":{"total":{"inputTokens":%d},"last":{"inputTokens":%d},"modelContextWindow":200000}}}`, total, 90000+i)
		out, _ := tr.fromServer([]byte(note))
		usage := decode(t, out)[0]["message"].(map[string]any)["usage"].(map[string]any)
		if usage["input_tokens"] != float64(90000+i) {
			t.Fatalf("turn %d: usage must follow last, got %v", i, usage)
		}
		tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"` + turn + `","status":"completed","items":[]}}}`))
	}
}

// A usage update outside a turn (the app-server sends one right after
// thread/resume) must not become an assistant event: the store would read it as
// a running turn that no result ever ends.
func TestTokenUsageUpdateOutsideTurnEmitsNothing(t *testing.T) {
	tr := readyTranslator(t, Options{})
	note := []byte(`{"method":"thread/tokenUsage/updated","params":{"threadId":"th1","tokenUsage":{"last":{"inputTokens":1},"modelContextWindow":200000}}}`)
	if out, send := tr.fromServer(note); len(out)+len(send) != 0 {
		t.Fatalf("usage before any turn produced output: %s %s", out, send)
	}

	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"th1","turn":{"id":"tu1","status":"inProgress","items":[]}}}`))
	tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu1","status":"completed","items":[]}}}`))
	if out, send := tr.fromServer(note); len(out)+len(send) != 0 {
		t.Fatalf("usage after the turn ended produced output: %s %s", out, send)
	}
}

func TestTokenUsageUpdateIgnoresOtherThreadsAndMissingWindows(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"th1","turn":{"id":"tu1","status":"inProgress","items":[]}}}`))
	other := []byte(`{"method":"thread/tokenUsage/updated","params":{"threadId":"other","tokenUsage":{"last":{"inputTokens":1},"modelContextWindow":200000}}}`)
	if out, send := tr.fromServer(other); len(out)+len(send) != 0 {
		t.Fatalf("other thread produced output: %s %s", out, send)
	}

	out, _ := tr.fromServer([]byte(`{"method":"thread/tokenUsage/updated","params":{"threadId":"th1","tokenUsage":{"last":{"inputTokens":1}}}}`))
	if got := decode(t, out); len(got) != 1 {
		t.Fatalf("usage without window: %v", got)
	}
	out, _ = tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu1","status":"completed","items":[]}}}`))
	if got := decode(t, out)[0]; got["modelUsage"] != nil {
		t.Fatalf("result must not invent a window: %v", got)
	}
}

func TestTurnResults(t *testing.T) {
	cases := []struct {
		name, completed, subtype, text string
		isErr                          bool
	}{
		{"completed", `{"id":"tu1","status":"completed","items":[]}`, "success", "the answer", false},
		{"failed", `{"id":"tu1","status":"failed","items":[],"error":{"message":"rate limited"}}`, "error_during_execution", "rate limited", true},
		{"interrupted", `{"id":"tu1","status":"interrupted","items":[]}`, "error_during_execution", "Interrupted", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := readyTranslator(t, Options{})
			tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
			tr.fromServer([]byte(`{"method":"item/completed","params":{"item":{"id":"a","type":"agentMessage","text":"the answer"}}}`))
			out, _ := tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":` + c.completed + `}}`))
			r := decode(t, out)[0]
			want := c.text
			if r["type"] != "result" || r["subtype"] != c.subtype || r["is_error"] != c.isErr || r["result"] != want || r["session_id"] != "th1" {
				t.Fatalf("%v", r)
			}
		})
	}
}

func TestFinalErrorNotificationEndsTurnOnce(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"th1","turn":{"id":"tu1","status":"inProgress","items":[]}}}`))
	if out, _ := tr.fromServer([]byte(`{"method":"error","params":{"threadId":"th1","turnId":"tu1","willRetry":true,"error":{"message":"hiccup"}}}`)); len(out) != 0 {
		t.Fatalf("a retried error must not end the turn: %s", out)
	}
	out, _ := tr.fromServer([]byte(`{"method":"error","params":{"threadId":"th1","turnId":"tu1","willRetry":false,"error":{"message":"fatal"}}}`))
	if r := decode(t, out); len(r) != 1 || r[0]["result"] != "fatal" || r[0]["is_error"] != true {
		t.Fatalf("%v", r)
	}
	out, _ = tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu1","status":"failed","items":[]}}}`))
	if len(out) != 0 {
		t.Fatalf("second result for the same turn: %s", out)
	}
}

func TestApprovals(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromServer([]byte(`{"method":"item/started","params":{"item":{"id":"f1","type":"fileChange","status":"inProgress","changes":[{"path":"a.go","kind":{"type":"add"},"diff":"+x"}]}}}`))
	req := func(id, method, params string) map[string]any {
		out, _ := tr.fromServer([]byte(`{"id":` + id + `,"method":"` + method + `","params":` + params + `}`))
		return decode(t, out)[0]
	}
	cmd := req("7", "item/commandExecution/requestApproval", `{"itemId":"c1","threadId":"th1","turnId":"tu1","command":"rm x","cwd":"/w","reason":"cleanup"}`)
	r := cmd["request"].(map[string]any)
	if cmd["type"] != "control_request" || r["subtype"] != "can_use_tool" || r["tool_name"] != "Bash" || r["input"].(map[string]any)["command"] != "rm x" {
		t.Fatalf("%v", cmd)
	}
	file := req(`"s-8"`, "item/fileChange/requestApproval", `{"itemId":"f1","threadId":"th1","turnId":"tu1","reason":"r"}`)
	if file["request"].(map[string]any)["tool_name"] != "Edit" || file["request"].(map[string]any)["input"].(map[string]any)["file_path"] != "a.go" {
		t.Fatalf("%v", file)
	}
	perm := req("9", "item/permissions/requestApproval", `{"itemId":"p","threadId":"th1","turnId":"tu1","cwd":"/w","permissions":{"network":{"enabled":true}}}`)

	answer := func(m map[string]any, behavior string) map[string]any {
		_, send := tr.fromClient([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"` + m["request_id"].(string) + `","response":{"behavior":"` + behavior + `"}}}`))
		return decode(t, send)[0]
	}
	if s := answer(cmd, "allow"); s["id"] != float64(7) || s["result"].(map[string]any)["decision"] != "accept" {
		t.Fatalf("%v", s)
	}
	if s := answer(file, "deny"); s["id"] != "s-8" || s["result"].(map[string]any)["decision"] != "decline" {
		t.Fatalf("%v", s)
	}
	if s := answer(perm, "allow"); s["result"].(map[string]any)["permissions"].(map[string]any)["network"] == nil {
		t.Fatalf("%v", s)
	}
	// An answer to nothing, or a second answer, sends nothing.
	if _, send := tr.fromClient([]byte(`{"type":"control_response","response":{"request_id":"nope","response":{"behavior":"allow"}}}`)); len(send) != 0 {
		t.Fatalf("%s", send)
	}
}

func TestUnsupportedServerRequestsAreAnswered(t *testing.T) {
	tr := readyTranslator(t, Options{})
	for method, key := range map[string]string{
		"item/tool/requestUserInput":        "result",
		"mcpServer/elicitation/request":     "result",
		"item/tool/call":                    "result",
		"account/chatgptAuthTokens/refresh": "error",
		"something/new":                     "error",
	} {
		out, send := tr.fromServer([]byte(`{"id":11,"method":"` + method + `","params":{}}`))
		s := decode(t, send)
		if len(out) != 0 || len(s) != 1 || s[0]["id"] != float64(11) || s[0][key] == nil {
			t.Errorf("%s: %v %s", method, s, out)
		}
	}
}

func TestInterrupt(t *testing.T) {
	tr := readyTranslator(t, Options{})
	line := []byte(`{"type":"control_request","request_id":"i1","request":{"subtype":"interrupt"}}`)
	out, send := tr.fromClient(line)
	if len(send) != 0 || decode(t, out)[0]["type"] != "control_response" {
		t.Fatalf("no turn: want only an ack, got %s %s", out, send)
	}
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	// The interrupt arrives before the turn id: it waits for it.
	if _, send = tr.fromClient(line); len(send) != 0 {
		t.Fatalf("%s", send)
	}
	_, send = tr.fromServer([]byte(`{"id":3,"result":{"turn":{"id":"tu1","items":[],"status":"inProgress"}}}`))
	s := decode(t, send)
	if len(s) != 1 || s[0]["method"] != "turn/interrupt" || s[0]["params"].(map[string]any)["turnId"] != "tu1" {
		t.Fatalf("%v", s)
	}
	_, send = tr.fromClient(line)
	if s := decode(t, send); s[0]["method"] != "turn/interrupt" {
		t.Fatalf("%v", s)
	}
}

func TestRequestErrorsSurface(t *testing.T) {
	cases := []struct {
		name string
		run  func(*translator) [][]byte
	}{
		{"initialize", func(tr *translator) [][]byte {
			tr.start()
			out, _ := tr.fromServer([]byte(`{"id":1,"error":{"code":-1,"message":"bad init"}}`))
			return out
		}},
		{"thread", func(tr *translator) [][]byte {
			tr.start()
			tr.fromServer([]byte(`{"id":1,"result":{}}`))
			out, _ := tr.fromServer([]byte(`{"id":2,"error":{"code":-1,"message":"no such thread"}}`))
			return out
		}},
		{"turn/start", func(tr *translator) [][]byte {
			tr.start()
			tr.fromServer([]byte(`{"id":1,"result":{}}`))
			tr.fromServer([]byte(`{"id":2,"result":{"thread":{"id":"th1"}}}`))
			tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
			out, _ := tr.fromServer([]byte(`{"id":3,"error":{"code":-1,"message":"model not found"}}`))
			return out
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := decode(t, c.run(newTranslator(Options{})))
			if len(out) != 1 || out[0]["type"] != "result" || out[0]["is_error"] != true || !strings.Contains(out[0]["result"].(string), "codex") {
				t.Fatalf("%v", out)
			}
		})
	}
}

func TestMessageAfterFailedStart(t *testing.T) {
	tr := newTranslator(Options{})
	tr.start()
	tr.fromServer([]byte(`{"id":1,"error":{"code":-1,"message":"x"}}`))
	out, send := tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"hi"}}`))
	if len(send) != 0 || decode(t, out)[0]["is_error"] != true {
		t.Fatalf("%s %s", out, send)
	}
}

func rateLimitInfo(t *testing.T, lines [][]byte) map[string]any {
	t.Helper()
	for _, m := range decode(t, lines) {
		if m["type"] == "rate_limit_event" {
			return m["rate_limit_info"].(map[string]any)
		}
	}
	t.Fatalf("no rate_limit_event in %s", lines)
	return nil
}

func TestRateLimitsAreReadOnceTheThreadIsReady(t *testing.T) {
	tr := newTranslator(Options{})
	tr.start()
	tr.fromServer([]byte(`{"id":1,"result":{}}`))
	_, send := tr.fromServer([]byte(`{"id":2,"result":{"thread":{"id":"th1"}}}`))
	m := decode(t, send)
	if len(m) != 1 || m[0]["method"] != "account/rateLimits/read" || m[0]["id"] != "rl-1" {
		t.Fatalf("read request: %v", m)
	}
}

// testdata/rate_limits_read.json is a real account/rateLimits/read answer
// (codex-cli 0.167.0, ChatGPT Plus) without the account fields.
func TestRateLimitsReadBecomesRateLimitEvent(t *testing.T) {
	tr := readyTranslator(t, Options{})
	raw, err := os.ReadFile("testdata/rate_limits_read.json")
	if err != nil {
		t.Fatal(err)
	}
	out, _ := tr.fromServer(raw)
	info := rateLimitInfo(t, out)
	w := info["unifiedWindows"].(map[string]any)
	five, seven := w["five_hour"].(map[string]any), w["seven_day"].(map[string]any)
	if info["status"] != "allowed" || five["utilization"] != 0.19 || five["resetsAt"] != 1793988653.0 ||
		seven["utilization"] != 0.04 || seven["resetsAt"] != 1794407669.0 || five["status"] != "allowed" {
		t.Fatalf("info: %v", info)
	}
}

func TestRateLimitsUpdateMergesSparseWindows(t *testing.T) {
	tr := readyTranslator(t, Options{})
	raw, _ := os.ReadFile("testdata/rate_limits_read.json")
	tr.fromServer(raw)
	out, _ := tr.fromServer([]byte(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":25,"windowDurationMins":300,"resetsAt":1793988653},"secondary":null}}}`))
	w := rateLimitInfo(t, out)["unifiedWindows"].(map[string]any)
	if w["five_hour"].(map[string]any)["utilization"] != 0.25 || w["seven_day"].(map[string]any)["utilization"] != 0.04 {
		t.Fatalf("windows: %v", w)
	}
}

// The rejected shape follows the Claude fixture rate_limit_rejected.jsonl.
// It was built from the schema: a real limit hit has not been captured.
func TestUsedUpWindowIsRejectedWithItsResetTime(t *testing.T) {
	tr := readyTranslator(t, Options{})
	out, _ := tr.fromServer([]byte(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":1793990000},"secondary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1794400000},"rateLimitReachedType":"rate_limit_reached"}}}`))
	info := rateLimitInfo(t, out)
	// With both windows used up the later reset ends the limit.
	if info["status"] != "rejected" || info["resetsAt"] != 1794400000.0 || info["rateLimitType"] != "seven_day" {
		t.Fatalf("info: %v", info)
	}
}

func TestUsedUpWindowWithoutResetTimeIsNotRejected(t *testing.T) {
	tr := readyTranslator(t, Options{})
	out, _ := tr.fromServer([]byte(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":null}}}}`))
	if info := rateLimitInfo(t, out); info["status"] != "allowed" {
		t.Fatalf("info: %v", info)
	}
}

func TestWindowsOfOtherLengthsAreNotShown(t *testing.T) {
	tr := readyTranslator(t, Options{})
	out, _ := tr.fromServer([]byte(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":50,"windowDurationMins":60,"resetsAt":1793988653}}}}`))
	for _, m := range decode(t, out) {
		if m["type"] == "rate_limit_event" {
			t.Fatalf("unexpected event: %v", m)
		}
	}
}

func TestUsageLimitErrorReadsRateLimitsAgain(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"id":3,"result":{"turn":{"id":"tu1"}}}`))
	out, send := tr.fromServer([]byte(`{"method":"turn/completed","params":{"turn":{"id":"tu1","status":"failed","error":{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded"}}}}`))
	res := decode(t, out)
	if res[0]["type"] != "result" || res[0]["is_error"] != true || !strings.Contains(res[0]["result"].(string), "usage limit") {
		t.Fatalf("result: %v", res)
	}
	m := decode(t, send)
	if len(m) != 1 || m[0]["method"] != "account/rateLimits/read" {
		t.Fatalf("send: %v", m)
	}
}

func startedTurn(t *testing.T) *translator {
	t.Helper()
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"id":3,"result":{"turn":{"id":"tu2","items":[],"status":"inProgress"}}}`))
	return tr
}

func TestErrorOfAnotherTurnIsIgnored(t *testing.T) {
	tr := startedTurn(t)
	out, _ := tr.fromServer([]byte(`{"method":"error","params":{"threadId":"th1","turnId":"tu1","willRetry":false,"error":{"message":"old"}}}`))
	if len(out) != 0 || !tr.turnActive {
		t.Fatalf("an error of an earlier turn ended the current one: %s", out)
	}
	out, _ = tr.fromServer([]byte(`{"method":"error","params":{"threadId":"th1","turnId":"tu2","willRetry":false,"error":{"message":"boom"}}}`))
	if r := decode(t, out); len(r) != 1 || r[0]["type"] != "result" || r[0]["result"] != "boom" {
		t.Fatalf("the current turn's error must end it: %v", r)
	}
}

func TestSteerFailureReplaysUserMessageOnce(t *testing.T) {
	tr := startedTurn(t)
	out, _ := tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"x"}}`))
	if n := len(decode(t, out)); n != 1 {
		t.Fatalf("the steering message is replayed once, got %d lines", n)
	}
	tr.fromServer([]byte(`{"id":4,"error":{"code":-32600,"message":"not steerable"}}`))
	out, send := tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu2","status":"completed","items":[]}}}`))
	replays := 0
	for _, m := range decode(t, out) {
		if m["type"] == "user" {
			replays++
		}
	}
	if replays != 0 {
		t.Fatalf("the requeued message was replayed again (%d)", replays)
	}
	if s := decode(t, send); len(s) != 1 || s[0]["method"] != "turn/start" {
		t.Fatalf("expected the requeued message to start a turn: %v", s)
	}
}

func TestTurnStartedOfAnotherThreadIsNotAdopted(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromClient([]byte(`{"type":"user","message":{"role":"user","content":"go"}}`))
	tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"other","turn":{"id":"foreign","status":"inProgress","items":[]}}}`))
	if tr.turnID != "" {
		t.Fatalf("adopted a foreign turn id %q", tr.turnID)
	}
	tr.fromServer([]byte(`{"method":"turn/started","params":{"threadId":"th1","turn":{"id":"tu1","status":"inProgress","items":[]}}}`))
	if tr.turnID != "tu1" {
		t.Fatalf("turn id = %q", tr.turnID)
	}
}

func TestTurnEndDropsUnansweredApprovals(t *testing.T) {
	tr := startedTurn(t)
	out, _ := tr.fromServer([]byte(`{"id":7,"method":"item/commandExecution/requestApproval","params":{"itemId":"c1","threadId":"th1","turnId":"tu2","command":"rm x"}}`))
	id := decode(t, out)[0]["request_id"].(string)
	tr.fromServer([]byte(`{"method":"turn/completed","params":{"threadId":"th1","turn":{"id":"tu2","status":"interrupted","items":[]}}}`))
	if len(tr.approvals) != 0 {
		t.Fatalf("approvals left after the turn ended: %v", tr.approvals)
	}
	_, send := tr.fromClient([]byte(`{"type":"control_response","response":{"request_id":"` + id + `","response":{"behavior":"allow"}}}`))
	if len(send) != 0 {
		t.Fatalf("an answer to a stale card sent %s", send)
	}
}

func TestAutoReviewVerdictIsShown(t *testing.T) {
	tr := readyTranslator(t, Options{})
	tr.fromServer([]byte(`{"method":"item/started","params":{"threadId":"th1","item":{"id":"c1","type":"commandExecution","command":"rm -rf x","cwd":"/w","status":"inProgress","commandActions":[]}}}`))
	out, _ := tr.fromServer([]byte(`{"method":"item/autoApprovalReview/completed","params":{"threadId":"th1","targetItemId":"c1","decisionSource":"agent","future":{"x":1},"action":{"type":"command"},"review":{"status":"denied","riskLevel":"high","rationale":"It deletes files."}}}`))
	g := decode(t, out)
	if len(g) != 1 {
		t.Fatalf("want one event: %v", g)
	}
	c := g[0]["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
	want := "Auto review: denied (risk: high)\n\nCommand: `rm -rf x`\n\nIt deletes files."
	if c["type"] != "text" || c["text"] != want {
		t.Fatalf("%v", c)
	}
}

func TestAutoReviewIgnoresEmptyAndForeignPayloads(t *testing.T) {
	tr := readyTranslator(t, Options{})
	for _, l := range []string{
		`{"method":"item/autoApprovalReview/completed","params":{"threadId":"th1"}}`,
		`{"method":"item/autoApprovalReview/completed","params":{"threadId":"other","review":{"status":"denied"}}}`,
		`{"method":"item/autoApprovalReview/started","params":{"threadId":"th1","review":{"status":"inProgress"}}}`,
	} {
		if out, _ := tr.fromServer([]byte(l)); len(out) != 0 {
			t.Fatalf("%s produced output", l)
		}
	}
}
