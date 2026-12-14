package stubclaude

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
)

type session struct {
	t     *testing.T
	in    io.WriteCloser
	out   *bufio.Reader
	codeC chan int
	last  stream.Event
}

func start(t *testing.T, args ...string) *session {
	t.Helper()
	// Real claude emits session_state_changed only with this set, and the
	// milepost host always sets it.
	t.Setenv("CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS", "1")
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{t: t, in: inW, out: bufio.NewReaderSize(outR, stream.MaxLine>>10), codeC: make(chan int, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = inW.Close() })
	go func() {
		s.codeC <- Run(ctx, args, inR, outW)
		_ = outW.Close()
	}()
	return s
}

func (s *session) send(b []byte) {
	s.t.Helper()
	if _, err := s.in.Write(append(b, '\n')); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) next() stream.Event {
	s.t.Helper()
	type res struct {
		e   stream.Event
		err error
	}
	c := make(chan res, 1)
	go func() {
		raw, err := s.out.ReadBytes('\n')
		if err != nil {
			c <- res{err: err}
			return
		}
		e, err := stream.Parse(raw)
		c <- res{e, err}
	}()
	select {
	case r := <-c:
		if r.err != nil {
			s.t.Fatalf("read: %v", r.err)
		}
		return r.e
	case <-time.After(20 * time.Second):
		s.t.Fatal("timeout waiting for output")
	}
	return stream.Event{}
}

// until reads events until one has the given kind (kind with state for
// session_state_changed) and returns the kinds seen, the match included.
func (s *session) until(kind string) []string {
	s.t.Helper()
	var got []string
	for {
		e := s.next()
		k := stream.Kind(e)
		if e.State != "" {
			k += ":" + e.State
		}
		got = append(got, k)
		if k == kind {
			s.last = e
			return got
		}
	}
}

func TestStubDefaultTurn(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("hello"))
	got := s.until("system/session_state_changed:idle")
	want := []string{
		"system/session_state_changed:running", "assistant", "assistant", "user",
		"result/success", "system/session_state_changed:idle",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStubLimitHitsTheUsageLimit(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-LIMIT"))
	got := s.until("system/session_state_changed:idle")
	want := []string{
		"system/session_state_changed:running", "rate_limit_event", "assistant",
		"result/success", "system/session_state_changed:idle",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
	// The process stays up and answers the next message like an idle turn.
	s.send(stream.UserMessage("again"))
	s.until("system/session_state_changed:idle")
}

func TestStubLimitEventFields(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-LIMIT"))
	s.until("rate_limit_event")
	var ev struct {
		Info struct {
			Status   string `json:"status"`
			ResetsAt int64  `json:"resetsAt"`
		} `json:"rate_limit_info"`
	}
	if err := json.Unmarshal(s.last.Raw, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Info.Status != "rejected" {
		t.Errorf("status = %q, want rejected", ev.Info.Status)
	}
	if d := time.Until(time.Unix(ev.Info.ResetsAt, 0)); d < 59*time.Minute || d > 61*time.Minute {
		t.Errorf("resetsAt is in %v, want about 1h", d)
	}
	s.until("result/success")
	var res struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
	}
	if err := json.Unmarshal(s.last.Raw, &res); err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.HasPrefix(res.Result, "Claude usage limit reached|resets at ") ||
		!strings.HasSuffix(res.Result, " (UTC)") {
		t.Errorf("result = %q (is_error %v)", res.Result, res.IsError)
	}
}

func TestStubReplaysUserMessage(t *testing.T) {
	s := start(t, "--replay-user-messages")
	s.until("system/init")
	s.send(stream.UserMessage("hello"))
	e := s.next()
	if e.Type != "user" || !strings.Contains(string(e.Raw), `"isReplay":true`) || !strings.Contains(string(e.Raw), `"content":"hello"`) {
		t.Fatalf("replay = %s", e.Raw)
	}
}

func TestStubApproveWaitsForAnswer(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-APPROVE"))
	got := s.until("control_request/can_use_tool")
	if strings.Join(got, ",") != "system/session_state_changed:running,assistant,system/session_state_changed:requires_action,control_request/can_use_tool" {
		t.Fatalf("got %v", got)
	}
	if s.last.ToolName != "Write" {
		t.Fatalf("tool = %q", s.last.ToolName)
	}
	s.send(stream.ControlResponse(s.last.RequestID, stream.Answer{Behavior: "deny", Message: "no"}))
	e := s.next()
	if e.Type != "user" || !strings.Contains(string(e.Raw), "denied: no") {
		t.Fatalf("tool_result = %s", e.Raw)
	}
	s.until("system/session_state_changed:idle")
}

func TestStubApproveAllow(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-APPROVE"))
	s.until("control_request/can_use_tool")
	s.send(stream.ControlResponse(s.last.RequestID, stream.Answer{Behavior: "allow"}))
	if e := s.next(); !strings.Contains(string(e.Raw), "File created") {
		t.Fatalf("tool_result = %s", e.Raw)
	}
}

func TestStubLongEmitsFillerThenAsks(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-LONG"))
	n := 0
	for {
		e := s.next()
		if stream.Kind(e) == "control_request/can_use_tool" {
			if e.ToolName != "Write" {
				t.Fatalf("tool = %q", e.ToolName)
			}
			break
		}
		// The Write tool_use that precedes the request is not a filler.
		if e.Type != "assistant" || strings.Contains(string(e.Raw), `"tool_use"`) {
			continue
		}
		n++
		if want := fmt.Sprintf(`"text":"Filler %d"`, n); !strings.Contains(string(e.Raw), want) {
			t.Fatalf("assistant %d = %s", n, e.Raw)
		}
	}
	if n != 450 {
		t.Fatalf("assistant events = %d, want 450", n)
	}
}

func TestStubAskUsesAnswer(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-ASK"))
	s.until("control_request/can_use_tool")
	if s.last.ToolName != "AskUserQuestion" || !strings.Contains(string(s.last.Raw), "Which color?") {
		t.Fatalf("request = %s", s.last.Raw)
	}
	s.send(stream.ControlResponse(s.last.RequestID, stream.Answer{
		Behavior:     "allow",
		UpdatedInput: json.RawMessage(`{"answers":{"Which color?":"Blue"}}`),
	}))
	s.until("assistant")
	if !strings.Contains(string(s.last.Raw), "Chosen: Blue") {
		t.Fatalf("assistant = %s", s.last.Raw)
	}
	s.until("system/session_state_changed:idle")
}

func TestStubChoicesEndsWithNumberedListAsText(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-CHOICES"))
	s.until("assistant")
	raw := string(s.last.Raw)
	for _, want := range []string{"1. Red", "2. Blue", "Which one do you prefer?"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("assistant lacks %q: %s", want, raw)
		}
	}
	if strings.Contains(raw, "AskUserQuestion") {
		t.Fatalf("assistant used a tool: %s", raw)
	}
	got := s.until("system/session_state_changed:idle")
	if !strings.Contains(strings.Join(got, ","), "result/success") {
		t.Fatalf("got %v, want a success result", got)
	}
}

func TestStubInterrupt(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-SLOW"))
	s.until("assistant")
	s.send(stream.Interrupt("int-1"))
	got := s.until("system/session_state_changed:idle")
	want := "control_response,result/error_during_execution,system/session_state_changed:idle"
	if strings.Join(got, ",") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}

func TestStubResumeSaysResumed(t *testing.T) {
	s := start(t, "--resume", "abc-123", "--model", "x")
	s.until("system/init")
	if !strings.Contains(string(s.last.Raw), `"session_id":"abc-123"`) {
		t.Fatalf("init = %s", s.last.Raw)
	}
	s.send(stream.UserMessage("hi"))
	s.until("assistant")
	if !strings.Contains(string(s.last.Raw), "Resumed abc-123") {
		t.Fatalf("assistant = %s", s.last.Raw)
	}
}

func TestStubSessionID(t *testing.T) {
	s := start(t, "--session-id", "sid-1")
	s.until("system/init")
	if !strings.Contains(string(s.last.Raw), `"session_id":"sid-1"`) {
		t.Fatalf("init = %s", s.last.Raw)
	}
}

func TestStubFailExitsOne(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-FAIL"))
	s.until("system/session_state_changed:running")
	select {
	case code := <-s.codeC:
		if code != 1 {
			t.Fatalf("exit = %d", code)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("did not exit")
	}
}

func TestStubEOFExits(t *testing.T) {
	s := start(t)
	s.until("system/init")
	_ = s.in.Close()
	select {
	case code := <-s.codeC:
		if code != 0 {
			t.Fatalf("exit = %d", code)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("did not exit")
	}
}

func TestStubQueuesMessageDuringApproval(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-APPROVE"))
	s.until("control_request/can_use_tool")
	req := s.last.RequestID
	s.send(stream.UserMessage("second"))
	s.send(stream.ControlResponse(req, stream.Answer{Behavior: "allow"}))
	s.until("system/session_state_changed:idle")
	got := s.until("assistant")
	if !strings.Contains(string(s.last.Raw), "Stub reply to: second") {
		t.Fatalf("got %v, assistant = %s", got, s.last.Raw)
	}
	s.until("system/session_state_changed:idle")
}

func TestStubSlowTimeoutRunsQueuedMessage(t *testing.T) {
	old := slowWait
	slowWait = 100 * time.Millisecond
	t.Cleanup(func() { slowWait = old })
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-SLOW"))
	s.until("assistant")
	s.send(stream.UserMessage("second"))
	got := s.until("system/session_state_changed:idle")
	if want := "user,result/success,system/session_state_changed:idle"; strings.Join(got, ",") != want {
		t.Fatalf("slow turn = %v, want %s", got, want)
	}
	s.until("assistant")
	if !strings.Contains(string(s.last.Raw), "Stub reply to: second") {
		t.Fatalf("assistant = %s", s.last.Raw)
	}
}

func TestStubHugePrintsLongToolResult(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-HUGE"))
	got := s.until("user")
	if strings.Join(got, ",") != "system/session_state_changed:running,assistant,user" {
		t.Fatalf("got %v", got)
	}
	if n := len(s.last.Raw); n < 5<<20 {
		t.Fatalf("tool result line is %d bytes", n)
	}
	s.until("system/session_state_changed:idle")
}

func TestStubDeafIgnoresStdin(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	code := make(chan int, 1)
	go func() { code <- Run(ctx, nil, inR, outW); _ = outW.Close() }()
	go func() { _, _ = io.Copy(io.Discard, outR) }()
	if _, err := inW.Write(append(stream.UserMessage("STUB-DEAF"), '\n')); err != nil {
		t.Fatal(err)
	}
	// The stub reads one more line into its own channel at most; a second
	// write must block.
	_, _ = inW.Write(append(stream.UserMessage("one"), '\n'))
	wrote := make(chan struct{})
	go func() { _, _ = inW.Write(append(stream.UserMessage("two"), '\n')); close(wrote) }()
	select {
	case <-wrote:
		t.Fatal("the stub read stdin after STUB-DEAF")
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	_ = inW.Close()
	select {
	case c := <-code:
		if c != 0 {
			t.Errorf("exit code = %d", c)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("stub did not end with ctx")
	}
}

func TestStubLazyInitWaitsForFirstMessage(t *testing.T) {
	s := start(t, "--init-after-first-message")
	s.send(stream.UserMessage("hello"))
	got := s.until("system/init")
	if len(got) != 1 {
		t.Fatalf("events before init: %v", got)
	}
	s.until("system/session_state_changed:idle")
}

func TestStubLazyInitSkippedByFailure(t *testing.T) {
	s := start(t, "--init-after-first-message")
	s.send(stream.UserMessage("STUB-FAIL"))
	got := s.until("system/session_state_changed:running")
	if len(got) != 1 {
		t.Fatalf("events before running: %v", got)
	}
	if code := <-s.codeC; code != 1 {
		t.Errorf("exit code = %d", code)
	}
}

// A resumed claude process must not reuse the IDs
// of an earlier process, or the owner's old answers would match new requests.
func TestStubIDsDifferBetweenRuns(t *testing.T) {
	ids := func() (string, string) {
		s := start(t)
		s.until("system/init")
		s.send(stream.UserMessage("STUB-APPROVE"))
		s.until("control_request/can_use_tool")
		return s.last.RequestID, string(s.last.Raw)
	}
	a, rawA := ids()
	b, rawB := ids()
	if a == b {
		t.Errorf("request IDs are equal: %s", a)
	}
	if rawA == rawB {
		t.Errorf("requests are equal: %s", rawA)
	}
}

func TestStubInterruptEndsPendingRequest(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-ASK"))
	s.until("control_request/can_use_tool")
	s.send(stream.Interrupt("int-2"))
	got := s.until("system/session_state_changed:idle")
	want := "control_response,result/error_during_execution,system/session_state_changed:idle"
	if strings.Join(got, ",") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}

func TestUserMessage(t *testing.T) {
	cases := []struct {
		name, line string
		text       string
		images     int
		ok         bool
	}{
		{"string content", `{"type":"user","message":{"role":"user","content":"hi"}}`, "hi", 0, true},
		{"text blocks joined", `{"type":"user","message":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}`, "a\nb", 0, true},
		{"images counted", `{"type":"user","message":{"content":[{"type":"image","source":{}},{"type":"text","text":"x"},{"type":"image","source":{}}]}}`, "x", 2, true},
		{"images only", `{"type":"user","message":{"content":[{"type":"image","source":{}}]}}`, "", 1, true},
		{"other block ignored", `{"type":"user","message":{"content":[{"type":"tool_result"}]}}`, "", 0, true},
		{"not a user line", `{"type":"assistant","message":{"content":"hi"}}`, "", 0, false},
		{"no content", `{"type":"user","message":{}}`, "", 0, false},
	}
	for _, c := range cases {
		var l inLine
		if err := json.Unmarshal([]byte(c.line), &l); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		text, images, ok := userMessage(l)
		if text != c.text || images != c.images || ok != c.ok {
			t.Errorf("%s: got (%q, %d, %v), want (%q, %d, %v)", c.name, text, images, ok, c.text, c.images, c.ok)
		}
	}
}

// The web UI draws the turn divider from duration_ms, num_turns and errors,
// so the stub's result lines must carry them like the recorded ones do.
func TestStubResultFields(t *testing.T) {
	read := func(name string) map[string]json.RawMessage {
		raw, err := os.ReadFile("../stream/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	// Fields real claude sets that the stub leaves out on purpose.
	skip := map[string]bool{
		"fast_mode_disabled_reason": true, "subagent_stats": true, "safety_stops": true,
		"api_error_status": true, "ttft_ms": true, "ttft_stream_ms": true, "time_to_request_ms": true,
		"first_content_frame_ms": true,
	}
	check := func(prompt, recorded string, wantTurns float64) {
		t.Helper()
		s := start(t)
		s.until("system/init")
		s.send(stream.UserMessage(prompt))
		s.until(recorded)
		var got map[string]any
		if err := json.Unmarshal(s.last.Raw, &got); err != nil {
			t.Fatal(err)
		}
		file := "result_success.jsonl"
		if recorded == "result/error_during_execution" {
			file = "result_error.jsonl"
		}
		for k := range read(file) {
			if _, ok := got[k]; !ok && !skip[k] {
				t.Errorf("%s: result lacks %q", prompt, k)
			}
		}
		if got["num_turns"] != wantTurns {
			t.Errorf("%s: num_turns = %v, want %v", prompt, got["num_turns"], wantTurns)
		}
		if d, _ := got["duration_ms"].(float64); d <= 0 {
			t.Errorf("%s: duration_ms = %v", prompt, got["duration_ms"])
		}
	}
	check("hello", "result/success", 1)
	check("STUB-LIMIT", "result/success", 1)
}

func TestStubInterruptResultCarriesErrors(t *testing.T) {
	s := start(t)
	s.until("system/init")
	s.send(stream.UserMessage("STUB-SLOW"))
	s.until("assistant")
	s.send(stream.Interrupt("int-1"))
	s.until("result/error_during_execution")
	var got struct {
		Errors []string `json:"errors"`
		Turns  int      `json:"num_turns"`
	}
	if err := json.Unmarshal(s.last.Raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Errors) == 0 || got.Turns < 1 {
		t.Errorf("errors = %v, num_turns = %d", got.Errors, got.Turns)
	}
}
