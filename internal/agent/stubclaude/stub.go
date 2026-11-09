// Package stubclaude is a scripted stand-in for `claude -p` with stream-json
// input and output. Host, server, e2e and preview tests run it instead of the
// real claude, so its lines follow the shapes recorded in
// internal/agent/stream/testdata.
package stubclaude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

// slowWait is how long STUB-SLOW waits for an interrupt.
var slowWait = 60 * time.Second

type inLine struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype string `json:"subtype"`
	} `json:"request"`
	Response struct {
		RequestID string `json:"request_id"`
		Response  struct {
			Behavior     string          `json:"behavior"`
			Message      string          `json:"message"`
			UpdatedInput json.RawMessage `json:"updatedInput"`
		} `json:"response"`
	} `json:"response"`
}

type stub struct {
	sessionID string
	resume    bool
	replay    bool
	// lazyInit holds system/init back until the first message, as real claude
	// does with stream-json input, and not at all when that message fails.
	lazyInit bool
	// states mirrors real claude, which emits session_state_changed only
	// when CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS is set.
	states bool
	out    io.Writer
	in     <-chan inLine
	seq    atomic.Int64
	first  bool
	// run keeps tool_use and request IDs apart between processes. A resumed
	// claude must not reuse an ID the owner answered before the resume.
	run string
	// images counts the image blocks of the message being answered.
	images int
	// queue holds user messages that arrived while a turn was waiting, as
	// real claude handles them after the current turn.
	queue []string
}

// Run plays the stub until stdin ends (exit code 0), STUB-FAIL or STUB-SIGNIN is received
// (1) or ctx is done (0). Flags other than --session-id, --resume,
// --replay-user-messages and --init-after-first-message are ignored,
// except --resume-session-at with STUB_REFUSE_CUT=1, which makes the stub exit.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) int {
	s := &stub{sessionID: "00000000-0000-4000-8000-000000000000", out: stdout, first: true,
		run: fmt.Sprintf("%08x", rand.Uint32()), states: os.Getenv("CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS") == "1"}
	cut := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--session-id" && i+1 < len(args):
			i++
			s.sessionID = args[i]
		case a == "--resume" && i+1 < len(args):
			i++
			s.sessionID = args[i]
			s.resume = true
		case a == "--replay-user-messages":
			s.replay = true
		case a == "--init-after-first-message":
			s.lazyInit = true
		case a == "--resume-session-at":
			cut = true
		}
	}
	// Real claude refuses a cut when the discarded range holds more than the
	// declared turn, and exits before it sends system/init.
	if cut && os.Getenv("STUB_REFUSE_CUT") == "1" {
		return 1
	}

	// A goroutine owns stdin so a turn can wait for a control message or
	// for ctx without blocking in a read.
	lines := make(chan inLine)
	s.in = lines
	go func() {
		defer close(lines)
		r := bufio.NewReaderSize(stdin, 64<<10)
		for {
			raw, err := r.ReadBytes('\n')
			if raw = bytes.TrimSpace(raw); len(raw) > 0 {
				var l inLine
				if json.Unmarshal(raw, &l) == nil {
					select {
					case lines <- l:
					case <-ctx.Done():
						return
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()

	emitInit := func() {
		s.emit(map[string]any{
			"type": "system", "subtype": "init", "cwd": ".", "session_id": s.sessionID,
			"tools": []string{"Bash", "Write", "AskUserQuestion"}, "mcp_servers": []any{},
			"model": "stub-claude", "permissionMode": "default", "uuid": s.uuid(),
		})
	}
	if !s.lazyInit {
		emitInit()
	}
	for {
		var text string
		if len(s.queue) > 0 {
			if ctx.Err() != nil {
				return 0
			}
			text, s.queue = s.queue[0], s.queue[1:]
		} else {
			select {
			case <-ctx.Done():
				return 0
			case l, ok := <-lines:
				if !ok {
					return 0
				}
				var isUser bool
				if text, s.images, isUser = userMessage(l); !isUser {
					s.ackInterrupt(l)
					continue
				}
			}
		}
		if s.lazyInit {
			if !strings.Contains(text, "STUB-FAIL") && !strings.Contains(text, "STUB-SIGNIN") {
				emitInit()
			}
			s.lazyInit = false
		}
		if code, done := s.turn(ctx, text); done {
			return code
		}
	}
}

// userText returns the text of a user message line.
func userText(l inLine) (string, bool) {
	text, _, ok := userMessage(l)
	return text, ok
}

// userMessage also reads the block array form that carries images: the text
// blocks joined, and how many image blocks there were. Without it a message
// with images was ignored and its turn never ended.
func userMessage(l inLine) (text string, images int, ok bool) {
	if l.Type != "user" {
		return "", 0, false
	}
	if json.Unmarshal(l.Message.Content, &text) == nil {
		return text, 0, true
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return "", 0, false
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image":
			images++
		}
	}
	return strings.Join(parts, "\n"), images, true
}

func (s *stub) uuid() string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", s.seq.Add(1))
}

func (s *stub) emit(v any) {
	b, _ := json.Marshal(v)
	_, _ = s.out.Write(append(b, '\n'))
}

func (s *stub) state(st string) {
	if !s.states {
		return
	}
	s.emit(map[string]any{"type": "system", "subtype": "session_state_changed", "state": st, "uuid": s.uuid(), "session_id": s.sessionID})
}

// modelUsage is what the web UI's context meter reads the window from. Without
// it (and the usage of assistant) the UI keeps paging back to find the inputs.
// The other fields follow modelUsage in stream/testdata/result_success.jsonl.
func modelUsage() map[string]any {
	return map[string]any{"stub-claude": map[string]any{
		"inputTokens": 1000, "outputTokens": 10, "cacheReadInputTokens": 0, "cacheCreationInputTokens": 0,
		"webSearchRequests": 0, "costUSD": 0.001, "contextWindow": 200000, "maxOutputTokens": 64000,
		"thinkingTokens": 0, "canonicalModel": "stub-claude", "provider": "firstParty", "costBasis": "list",
	}}
}

// resultLine is a result line with the fields of stream/testdata/result_success.jsonl
// (and result_error.jsonl for an error). The web UI reads duration_ms,
// num_turns and errors from it to draw the turn divider.
func (s *stub) resultLine(subtype string, isError bool, text string, numTurns int) map[string]any {
	line := map[string]any{
		"type": "result", "subtype": subtype, "is_error": isError, "result": text,
		"session_id": s.sessionID, "uuid": s.uuid(),
		"duration_ms": 1500, "duration_api_ms": 1200, "num_turns": numTurns,
		"stop_reason": "end_turn", "terminal_reason": "completed", "permission_denials": []any{},
		"total_cost_usd": 0.001,
		"usage": map[string]any{
			"input_tokens": 1000, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0,
			"output_tokens": 10, "service_tier": "standard", "speed": "standard",
		},
		"modelUsage": modelUsage(), "model_usage_since_last_result": modelUsage(),
		"fast_mode_state": "off", "queued_turn_count": 0, "result_index": 0,
	}
	if subtype == "error_during_execution" {
		// An interrupted tool, as in result_error.jsonl.
		line["stop_reason"] = "tool_use"
		line["terminal_reason"] = "aborted_tools"
		line["errors"] = []string{"[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=tool_use"}
	}
	return line
}

func (s *stub) assistant(block map[string]any) {
	s.emit(map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"model": "stub-claude", "id": "msg_" + s.uuid(), "type": "message", "role": "assistant",
			"content": []any{block}, "stop_reason": nil,
			"usage": map[string]any{"input_tokens": 1000, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0, "output_tokens": 10},
		},
		"parent_tool_use_id": nil, "session_id": s.sessionID, "uuid": s.uuid(),
	})
}

func (s *stub) text(t string) {
	if s.first && s.resume {
		t = "Resumed " + s.sessionID
	}
	s.first = false
	s.assistant(map[string]any{"type": "text", "text": t})
}

func (s *stub) toolUse(name string, input map[string]any) string {
	id := "toolu_" + s.run + "_" + s.uuid()
	s.assistant(map[string]any{"type": "tool_use", "id": id, "name": name, "input": input})
	return id
}

func (s *stub) toolResult(id, content string) {
	s.emit(map[string]any{
		"type": "user",
		"message": map[string]any{"role": "user", "content": []any{
			map[string]any{"tool_use_id": id, "type": "tool_result", "content": content},
		}},
		"parent_tool_use_id": nil, "session_id": s.sessionID, "uuid": s.uuid(),
	})
}

func (s *stub) result(subtype string, isError bool, text string) {
	s.emit(s.resultLine(subtype, isError, text, 1))
}

// turn handles one user message. done reports that the process must exit
// with code.
func (s *stub) turn(ctx context.Context, text string) (code int, done bool) {
	if s.replay {
		s.emit(map[string]any{
			"type":     "user",
			"message":  map[string]any{"role": "user", "content": text},
			"isReplay": true, "parent_tool_use_id": nil, "session_id": s.sessionID, "uuid": s.uuid(),
		})
	}
	s.state("running")
	switch {
	case strings.Contains(text, "STUB-FAIL"):
		_, _ = fmt.Fprintln(os.Stderr, "stub failure")
		return 1, true
	case strings.Contains(text, "STUB-SIGNIN"):
		// What claude prints when the login is gone, before any system/init.
		_, _ = fmt.Fprintln(os.Stderr, "Not logged in · Please run /login")
		return 1, true
	case strings.Contains(text, "STUB-LIMIT"):
		// A usage limit hit, shaped like stream/testdata/rate_limit_rejected.jsonl
		// and refine's usage-limit.json. The text's hour matches resetsAt in
		// UTC so the store's two sources of resume_at agree.
		reset := time.Now().Add(time.Hour)
		s.emit(map[string]any{
			"type": "rate_limit_event",
			"rate_limit_info": map[string]any{
				"status": "rejected", "resetsAt": reset.Unix(), "rateLimitType": "five_hour",
				"overageStatus": "rejected", "overageDisabledReason": "org_level_disabled", "isUsingOverage": false,
			},
			"uuid": s.uuid(), "session_id": s.sessionID,
		})
		limit := "Claude usage limit reached|resets at " + reset.UTC().Format("3pm") + " (UTC)"
		s.text(limit)
		s.result("success", true, limit)
		s.state("idle")
		return 0, false
	case strings.Contains(text, "STUB-LONG"):
		// More events than one page of the web UI's conversation, ending in
		// the STUB-APPROVE permission request.
		for i := 1; i <= 450; i++ {
			s.text(fmt.Sprintf("Filler %d", i))
		}
		// The meter needs a result with modelUsage inside the newest page.
		// num_turns 0 keeps the web UI from drawing a turn divider for it.
		s.emit(s.resultLine("success", false, "", 0))
		fallthrough
	case strings.Contains(text, "STUB-APPROVE"):
		input := map[string]any{"file_path": "stub.txt", "content": "stub"}
		id := s.toolUse("Write", input)
		resp, ok := s.askPermission(ctx, "Write", id, input)
		if !ok {
			return 0, true
		}
		if resp.Interrupted {
			return 0, false
		}
		if resp.Behavior == "deny" {
			s.toolResult(id, "denied: "+resp.Message)
		} else {
			s.toolResult(id, "File created")
		}
	case strings.Contains(text, "STUB-ASK"):
		input := map[string]any{"questions": []any{map[string]any{
			"question": "Which color?", "header": "Color", "multiSelect": false,
			"options": []any{
				map[string]any{"label": "Red", "description": "Choose Red"},
				map[string]any{"label": "Blue", "description": "Choose Blue"},
			},
		}}}
		id := s.toolUse("AskUserQuestion", input)
		resp, ok := s.askPermission(ctx, "AskUserQuestion", id, input)
		if !ok {
			return 0, true
		}
		if resp.Interrupted {
			return 0, false
		}
		if resp.Behavior == "deny" {
			s.toolResult(id, "denied: "+resp.Message)
		} else {
			s.toolResult(id, "Answered")
			s.text("Chosen: " + chosen(resp.UpdatedInput, "Which color?"))
		}
	case strings.Contains(text, "STUB-CHOICES"):
		// A question with numbered options as plain text and no
		// AskUserQuestion call, the shape the web UI turns into reply buttons.
		s.text("There are two colors to pick from.\n\n1. Red\n2. Blue\n\nWhich one do you prefer?")
	case strings.Contains(text, "STUB-HUGE"):
		// One 5 MiB tool result line, for the host's long line handling.
		id := s.toolUse("Bash", map[string]any{"command": "cat huge.log"})
		s.toolResult(id, strings.Repeat("x", 5<<20))
	case strings.Contains(text, "STUB-DEAF"):
		// Stops reading stdin until ctx ends or the process is killed, so a
		// host's writes block once the pipe is full. The timer keeps Go's
		// deadlock detector from ending the process when ctx never ends.
		t := time.NewTimer(time.Hour)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		return 0, true
	case strings.Contains(text, "STUB-BG"):
		// A tool that leaves a process behind in claude's process group, as a
		// backgrounded dev server does. Its output goes to /dev/null so it does
		// not hold the stub's stdout open.
		bg := exec.Command("sleep", "60")
		if err := bg.Start(); err != nil {
			s.text("Background failed: " + err.Error())
		} else {
			s.text(fmt.Sprintf("Background pid %d", bg.Process.Pid))
		}
	case strings.Contains(text, "STUB-SLOW"):
		id := s.toolUse("Bash", map[string]any{"command": "sleep 60"})
		switch s.waitInterrupt(ctx) {
		case waitAborted:
			return 0, true
		case waitInterrupted:
			s.result("error_during_execution", true, "")
			s.state("idle")
			return 0, false
		}
		// Nothing interrupted the tool, so it finishes like in real claude.
		s.toolResult(id, "")
	default:
		reply := "Stub reply to: " + text
		if s.images > 0 {
			reply += fmt.Sprintf(" (%d image)", s.images)
		}
		s.text(reply)
		id := s.toolUse("Bash", map[string]any{"command": "echo stub"})
		s.toolResult(id, "stub")
	}
	s.result("success", false, "ok")
	s.state("idle")
	return 0, false
}

type answer struct {
	Behavior, Message string
	UpdatedInput      json.RawMessage
	// Interrupted reports that an interrupt ended the turn instead of an
	// answer; the stub has sent the result and the idle state already.
	Interrupted bool
}

// askPermission sends a can_use_tool request and waits for its response. ok is
// false when stdin closed or ctx ended first.
func (s *stub) askPermission(ctx context.Context, tool, toolUseID string, input map[string]any) (answer, bool) {
	s.state("requires_action")
	reqID := "req-" + s.run + "_" + s.uuid()
	s.emit(map[string]any{
		"type": "control_request", "request_id": reqID,
		"request": map[string]any{
			"subtype": "can_use_tool", "tool_name": tool, "display_name": tool,
			"input": input, "tool_use_id": toolUseID,
		},
	})
	for {
		select {
		case <-ctx.Done():
			return answer{}, false
		case l, ok := <-s.in:
			if !ok {
				return answer{}, false
			}
			if t, ok := userText(l); ok {
				s.queue = append(s.queue, t)
			}
			if s.ackInterrupt(l) {
				s.result("error_during_execution", true, "")
				s.state("idle")
				return answer{Interrupted: true}, true
			}
			if l.Type == "control_response" && l.Response.RequestID == reqID {
				r := l.Response.Response
				return answer{Behavior: r.Behavior, Message: r.Message, UpdatedInput: r.UpdatedInput}, true
			}
		}
	}
}

type waitOutcome int

const (
	waitInterrupted waitOutcome = iota
	waitTimedOut
	waitAborted
)

// waitInterrupt answers an interrupt control_request. It reports a timeout
// when nothing came in slowWait, and an abort when stdin closed or ctx ended.
func (s *stub) waitInterrupt(ctx context.Context) waitOutcome {
	timer := time.NewTimer(slowWait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return waitAborted
		case <-timer.C:
			return waitTimedOut
		case l, ok := <-s.in:
			if !ok {
				return waitAborted
			}
			if t, ok := userText(l); ok {
				s.queue = append(s.queue, t)
			}
			if s.ackInterrupt(l) {
				return waitInterrupted
			}
		}
	}
}

// ackInterrupt answers an interrupt control_request and reports whether l was
// one. Real claude acknowledges it whatever it is doing.
func (s *stub) ackInterrupt(l inLine) bool {
	if l.Type != "control_request" || l.Request.Subtype != "interrupt" {
		return false
	}
	s.emit(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": l.RequestID,
	}})
	return true
}

// chosen reads the label for question from updatedInput.answers. A list of
// labels is joined with ", ".
func chosen(updated json.RawMessage, question string) string {
	var in struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if json.Unmarshal(updated, &in) != nil {
		return ""
	}
	raw := in.Answers[question]
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return strings.Join(many, ", ")
	}
	return ""
}
