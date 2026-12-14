// Package stream reads and writes claude's stream-json protocol: it parses
// the lines claude prints, decides which ones milepost stores, shortens huge
// ones, and builds the lines milepost writes to claude's stdin. It is a leaf
// package so the store can use it without importing the agent host.
package stream

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// MaxLine is the longest stdout line a reader should accept.
	MaxLine = 32 << 20

	truncateOver = 64 << 10
	keepEnds     = 16 << 10
)

// Event is the part of a stdout line milepost looks at. Raw is the whole line.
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

// DefaultDenyMessage replaces an empty deny reason. Claude Code turns the
// message into the content of an is_error tool_result, and the API rejects
// empty content there (400) on this and every later turn of the session.
const DefaultDenyMessage = "The user denied this tool call."

// ControlResponse is the stdin line that answers a can_use_tool request.
func ControlResponse(requestID string, a Answer) []byte {
	var body any
	if a.Behavior == "deny" {
		msg := a.Message
		if strings.TrimSpace(msg) == "" {
			msg = DefaultDenyMessage
		}
		body = denyBody{Behavior: a.Behavior, Message: msg}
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

// ResponseRequestID is the request_id a control_response line answers, or ""
// when the line is not a control_response.
func ResponseRequestID(raw []byte) string {
	var l struct {
		Type     string `json:"type"`
		Response struct {
			RequestID string `json:"request_id"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &l) != nil || l.Type != "control_response" {
		return ""
	}
	return l.Response.RequestID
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

// ImageRef points at an image file milepost stores. Stored events carry it in
// place of the base64 data so agent_events never holds image bytes.
type ImageRef struct{ ID, MediaType string }

type refSource struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	MediaType string `json:"media_type"`
}

type base64Source struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type imageBlock struct {
	Type   string `json:"type"`
	Source any    `json:"source"`
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// UserMessageWithImages is the stdin line that sends a user message with
// images, as references. The text block is left out when text is empty.
func UserMessageWithImages(text string, refs []ImageRef) []byte {
	content := make([]any, 0, len(refs)+1)
	if text != "" {
		content = append(content, textBlock{"text", text})
	}
	for _, r := range refs {
		content = append(content, imageBlock{"image", refSource{"milepost_ref", r.ID, r.MediaType}})
	}
	return marshal(struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content []any  `json:"content"`
		} `json:"message"`
	}{Type: "user", Message: struct {
		Role    string `json:"role"`
		Content []any  `json:"content"`
	}{Role: "user", Content: content}})
}

// RefIDs lists the milepost_ref image ids of a user message line, in order.
func RefIDs(line []byte) []string {
	var ids []string
	_, _ = rewriteImages(line, func(block map[string]json.RawMessage) (json.RawMessage, bool, error) {
		if sourceType(block) == "milepost_ref" {
			var r refSource
			if json.Unmarshal(block["source"], &r) == nil {
				ids = append(ids, r.ID)
			}
		}
		return nil, false, nil
	})
	return ids
}

// InlineImages replaces each milepost_ref block with a base64 image block, the
// form claude reads. It returns the first load error.
func InlineImages(line []byte, load func(id string) (data []byte, mediaType string, err error)) ([]byte, error) {
	return rewriteImages(line, func(block map[string]json.RawMessage) (json.RawMessage, bool, error) {
		if sourceType(block) != "milepost_ref" {
			return nil, false, nil
		}
		var r refSource
		if err := json.Unmarshal(block["source"], &r); err != nil {
			return nil, false, err
		}
		data, mediaType, err := load(r.ID)
		if err != nil {
			return nil, false, err
		}
		enc := base64.StdEncoding.EncodeToString(data)
		return marshal(imageBlock{"image", base64Source{"base64", mediaType, enc}}), true, nil
	})
}

// ExtractImages replaces each base64 image block under message.content with a
// milepost_ref block, so the stored event stays small and Truncate never has to
// cut inside image data. A block that cannot be saved becomes a text
// placeholder: dropping the image beats losing the event.
func ExtractImages(line []byte, save func(data []byte) (ImageRef, error)) []byte {
	out, err := rewriteImages(line, func(block map[string]json.RawMessage) (json.RawMessage, bool, error) {
		if sourceType(block) != "base64" {
			return nil, false, nil
		}
		dropped := marshal(textBlock{"text", "[image dropped]"})
		var s base64Source
		if err := json.Unmarshal(block["source"], &s); err != nil {
			return dropped, true, nil
		}
		data, err := base64.StdEncoding.DecodeString(s.Data)
		if err != nil {
			return dropped, true, nil
		}
		ref, err := save(data)
		if err != nil {
			return dropped, true, nil
		}
		return marshal(imageBlock{"image", refSource{"milepost_ref", ref.ID, ref.MediaType}}), true, nil
	})
	if err != nil {
		return line
	}
	return out
}

// sourceType is the source.type of an image block, or "" for any other block.
func sourceType(block map[string]json.RawMessage) string {
	var t string
	if json.Unmarshal(block["type"], &t) != nil || t != "image" {
		return ""
	}
	var s struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(block["source"], &s)
	return s.Type
}

// rewriteImages offers every image block under message.content to fn. When fn
// reports a replacement, the new content is spliced into the original bytes so
// the rest of the line keeps its order. A line that changes nothing, or that
// does not parse, is returned as is.
func rewriteImages(line []byte, fn func(block map[string]json.RawMessage) (json.RawMessage, bool, error)) ([]byte, error) {
	// Most lines have no image; skip decoding them.
	if !bytes.Contains(line, []byte(`"image"`)) {
		return line, nil
	}
	start, end, ok := contentSpan(line)
	if !ok {
		return line, nil
	}
	content := line[start:end]
	next, changed, err := rewriteValue(content, fn)
	if err != nil {
		return nil, err
	}
	if !changed {
		return line, nil
	}
	out := make([]byte, 0, len(line)-len(content)+len(next))
	out = append(out, line[:start]...)
	out = append(out, next...)
	return append(out, line[end:]...), nil
}

// contentSpan returns the byte range of the top-level message.content value.
// It goes by decoder offsets, not by searching for the bytes, so an identical
// structure earlier in the line cannot be mistaken for it. Like
// json.Unmarshal, the last duplicate key wins.
func contentSpan(line []byte) (start, end int, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(line))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return 0, 0, false
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return 0, 0, false
		}
		if kt != "message" {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return 0, 0, false
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			// Not an object (Unmarshal would fail too); skip the rest.
			return 0, 0, false
		}
		for dec.More() {
			ik, err := dec.Token()
			if err != nil {
				return 0, 0, false
			}
			var raw json.RawMessage
			if dec.Decode(&raw) != nil {
				return 0, 0, false
			}
			if ik == "content" {
				end = int(dec.InputOffset())
				start = end - len(raw)
				ok = true
			}
		}
		if _, err := dec.Token(); err != nil {
			return 0, 0, false
		}
	}
	return start, end, ok
}

func rewriteValue(raw json.RawMessage, fn func(map[string]json.RawMessage) (json.RawMessage, bool, error)) (json.RawMessage, bool, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return raw, false, nil
	}
	switch raw[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return raw, false, nil
		}
		changed := false
		for i, it := range items {
			n, ok, err := rewriteValue(it, fn)
			if err != nil {
				return nil, false, err
			}
			if ok {
				items[i] = n
				changed = true
			}
		}
		if !changed {
			return raw, false, nil
		}
		return marshal(items), true, nil
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return raw, false, nil
		}
		if n, ok, err := fn(obj); err != nil || ok {
			return n, ok, err
		}
		changed := false
		for k, v := range obj {
			n, ok, err := rewriteValue(v, fn)
			if err != nil {
				return nil, false, err
			}
			if ok {
				obj[k] = n
				changed = true
			}
		}
		if !changed {
			return raw, false, nil
		}
		return marshal(obj), true, nil
	}
	return raw, false, nil
}

// PrependText puts text in front of the text of a user message line. The
// content is a string for a plain message and a list of blocks when images
// are attached.
func PrependText(line []byte, text string) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(line, &top); err != nil {
		return nil, err
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(top["message"], &msg); err != nil {
		return nil, fmt.Errorf("stream: message: %w", err)
	}
	var s string
	if err := json.Unmarshal(msg["content"], &s); err == nil {
		msg["content"] = marshal(text + s)
	} else {
		var blocks []json.RawMessage
		if err := json.Unmarshal(msg["content"], &blocks); err != nil {
			return nil, fmt.Errorf("stream: content: %w", err)
		}
		blocks = append([]json.RawMessage{marshal(textBlock{"text", text})}, blocks...)
		msg["content"] = marshal(blocks)
	}
	top["message"] = marshal(msg)
	return marshal(top), nil
}
