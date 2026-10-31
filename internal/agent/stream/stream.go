// Package stream reads and writes claude's stream-json protocol: it parses
// the lines claude prints, decides which ones fuda stores, shortens huge
// ones, and builds the lines fuda writes to claude's stdin. It is a leaf
// package so the store can use it without importing the agent host.
package stream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

const (
	// MaxLine is the longest stdout line a reader should accept.
	MaxLine = 32 << 20

	truncateOver = 64 << 10
	keepEnds     = 16 << 10
)

// Event is the part of a stdout line fuda looks at. Raw is the whole line.
type Event struct {
	Type      string
	Subtype   string
	State     string
	RequestID string
	ToolName  string
	Raw       []byte
}

type line struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	State     string `json:"state"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype  string `json:"subtype"`
		ToolName string `json:"tool_name"`
	} `json:"request"`
}

// Parse decodes one stdout line. A line without a type is an error because
// every claude event has one.
func Parse(raw []byte) (Event, error) {
	var l line
	if err := json.Unmarshal(raw, &l); err != nil {
		return Event{}, fmt.Errorf("stream: parse line: %w", err)
	}
	if l.Type == "" {
		return Event{}, errors.New("stream: line has no type")
	}
	e := Event{Type: l.Type, Subtype: l.Subtype, Raw: raw}
	if l.Type == "system" && l.Subtype == "session_state_changed" {
		e.State = l.State
	}
	if l.Type == "control_request" {
		// The subtype of a control_request lives inside "request".
		e.Subtype = l.Request.Subtype
		if l.Request.Subtype == "can_use_tool" {
			e.RequestID = l.RequestID
			e.ToolName = l.Request.ToolName
		}
	}
	return e, nil
}

// Kind is the event's type, plus "/" and the subtype when there is one.
func Kind(e Event) string {
	if e.Subtype == "" {
		return e.Type
	}
	return e.Type + "/" + e.Subtype
}

// Keep reports whether the event is stored. Unknown events are kept so a new
// event type is not lost.
func Keep(e Event) bool {
	switch Kind(e) {
	case "system/thinking_tokens", "system/ui_status":
		return false
	}
	if e.Type == "rate_limit_event" {
		var r struct {
			Info struct {
				Status string `json:"status"`
			} `json:"rate_limit_info"`
		}
		if json.Unmarshal(e.Raw, &r) == nil && r.Info.Status == "allowed" {
			return false
		}
	}
	return true
}

// Truncate shortens every string value longer than 64 KiB anywhere in the
// line to its first and last 16 KiB. claude repeats tool output in
// message.content and again in tool_use_result, so a walk of the whole line
// is needed. The thinking and signature fields of thinking blocks are left
// as they are. A line with nothing too long is returned as is.
func Truncate(raw []byte) []byte {
	if len(raw) <= truncateOver {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	// UseNumber keeps large integers byte-faithful when the line is re-encoded.
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	out, changed := truncateValue(v)
	if !changed {
		return raw
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return raw
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

func truncateValue(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		return shorten(x)
	case []any:
		changed := false
		for i, e := range x {
			if n, ok := truncateValue(e); ok {
				x[i] = n
				changed = true
			}
		}
		return x, changed
	case map[string]any:
		changed := false
		thinking := x["type"] == "thinking" || x["type"] == "redacted_thinking"
		for k, e := range x {
			if thinking && (k == "thinking" || k == "signature") {
				continue
			}
			if n, ok := truncateValue(e); ok {
				x[k] = n
				changed = true
			}
		}
		return x, changed
	}
	return v, false
}

func shorten(s string) (string, bool) {
	if len(s) <= truncateOver {
		return s, false
	}
	head := s[:keepEnds]
	// Step back to a rune boundary so the cut never splits a character.
	for len(head) > 0 && !utf8.ValidString(head) {
		head = head[:len(head)-1]
	}
	tail := s[len(s)-keepEnds:]
	for len(tail) > 0 && !utf8.ValidString(tail) {
		tail = tail[1:]
	}
	omitted := len(s) - len(head) - len(tail)
	return head + fmt.Sprintf("\n[... %d bytes omitted ...]\n", omitted) + tail, true
}

func marshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	// The values are plain structs and strings, so encoding cannot fail.
	_ = enc.Encode(v)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// UserMessage is the stdin line that sends a user message.
func UserMessage(text string) []byte {
	return marshal(struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}{Type: "user", Message: struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}{Role: "user", Content: text}})
}

// Answer is the reply to a can_use_tool request. Behavior is "allow" (with
// UpdatedInput) or "deny" (with Message).
type Answer struct {
	Behavior     string
	UpdatedInput json.RawMessage
	Message      string
}

type allowBody struct {
	Behavior     string          `json:"behavior"`
	UpdatedInput json.RawMessage `json:"updatedInput"`
}

type denyBody struct {
	Behavior string `json:"behavior"`
	Message  string `json:"message"`
}

// ControlResponse is the stdin line that answers a can_use_tool request.
func ControlResponse(requestID string, a Answer) []byte {
	var body any
	if a.Behavior == "deny" {
		body = denyBody{Behavior: a.Behavior, Message: a.Message}
	} else {
		in := a.UpdatedInput
		if len(bytes.TrimSpace(in)) == 0 {
			in = json.RawMessage("{}")
		}
		body = allowBody{Behavior: a.Behavior, UpdatedInput: in}
	}
	type inner struct {
		Subtype   string `json:"subtype"`
		RequestID string `json:"request_id"`
		Response  any    `json:"response"`
	}
	return marshal(struct {
		Type     string `json:"type"`
		Response inner  `json:"response"`
	}{"control_response", inner{"success", requestID, body}})
}

// Interrupt is the stdin line that stops the current turn.
func Interrupt(requestID string) []byte {
	return marshal(struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}{Type: "control_request", RequestID: requestID, Request: struct {
		Subtype string `json:"subtype"`
	}{"interrupt"}})
}
