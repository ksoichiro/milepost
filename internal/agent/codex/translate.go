package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// Request kinds milepost tracks the response of.
const (
	kindInit      = "initialize"
	kindThread    = "thread"
	kindTurn      = "turn/start"
	kindSteer     = "turn/steer"
	kindInterrupt = "turn/interrupt"
	kindRateLimit = "account/rateLimits/read" // method name, not a pendingReq kind

	// rateLimitIDPrefix marks the ids of rate limit reads. They are strings
	// so that they do not share the numbering of the requests that drive the
	// conversation.
	rateLimitIDPrefix = "rl-"
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type pendingReq struct {
	kind  string
	input json.RawMessage // the user message content a turn/start or turn/steer carries
}

// queued is a user message waiting for a turn. replayed is set for a message
// that was already recorded, so running it later does not record it twice.
type queued struct {
	content  json.RawMessage
	replayed bool
}

type approval struct {
	rpcID     json.RawMessage
	method    string
	requested json.RawMessage // permissions request: what to grant on allow
}

// translator is the pure state machine behind Wrap. It takes one line from
// either side and returns the lines to emit to the host (out) and to send to
// the app-server (send). It does no I/O so tests can drive it directly.
type translator struct {
	opt  Options
	logf func(string, ...any)

	mu     sync.Mutex
	nextID int64
	nextRL int64
	reqs   map[int64]pendingReq

	failed   bool // the handshake or thread setup failed; nothing more will run
	ready    bool // thread/start or thread/resume answered
	threadID string
	model    string
	cwd      string

	turnActive  bool   // a turn/start was sent and its turn has not ended
	turnID      string // empty until turn/start answers or turn/started arrives
	interruptIt bool   // an interrupt arrived before the turn id was known
	lastText    string // last agent message of the turn, the result text
	turnEnded   map[string]bool

	queue []queued // user messages waiting for a turn

	approvals map[string]approval
	nextAppr  int64

	limits limitState // newest plan usage, merged from sparse updates

	contextWindow int64 // newest app-server modelContextWindow for the thread

	started  map[string]bool            // item ids whose tool_use was emitted
	changes  map[string]json.RawMessage // fileChange item id -> changes, for approvals
	commands map[string]string          // commandExecution item id -> command, for auto review notes
}

func newTranslator(opt Options) *translator {
	logf := opt.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &translator{
		opt: opt, logf: logf, reqs: map[int64]pendingReq{}, approvals: map[string]approval{},
		started: map[string]bool{}, changes: map[string]json.RawMessage{}, commands: map[string]string{}, turnEnded: map[string]bool{},
	}
}

// out and send collect the lines of one call.
type batch struct {
	out, send [][]byte
}

func marshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	// The values are maps and plain structs, so encoding cannot fail.
	_ = enc.Encode(v)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

type obj = map[string]any

func (b *batch) emit(v any)       { b.out = append(b.out, marshal(v)) }
func (b *batch) sendRaw(l []byte) { b.send = append(b.send, l) }

func (t *translator) request(b *batch, method string, params any, p pendingReq) {
	t.nextID++
	t.reqs[t.nextID] = p
	b.sendRaw(marshal(obj{"id": t.nextID, "method": method, "params": params}))
}

// start returns the lines that open the handshake.
func (t *translator) start() (out, send [][]byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b batch
	t.request(&b, "initialize", obj{"clientInfo": obj{"name": "milepost", "title": "milepost", "version": clientVersion}},
		pendingReq{kind: kindInit})
	return b.out, b.send
}

// threadSettings maps Mode onto the settings the thread takes.
func (t *translator) threadSettings() obj {
	sandbox, approval, reviewer := "workspace-write", "on-request", ""
	switch t.opt.Mode {
	case "read-only":
		sandbox = "read-only"
	case "auto-review":
		reviewer = "auto_review"
	case "full-access":
		sandbox, approval = "danger-full-access", "never"
	}
	if t.opt.ReadOnlyChat {
		sandbox, approval, reviewer = "read-only", "never", ""
	}
	p := obj{"sandbox": sandbox, "approvalPolicy": approval}
	if reviewer != "" {
		p["approvalsReviewer"] = reviewer
	}
	if t.opt.Cwd != "" {
		p["cwd"] = t.opt.Cwd
	}
	if t.opt.Model != "" {
		p["model"] = t.opt.Model
	}
	if t.opt.DeveloperInstructions != "" {
		p["developerInstructions"] = t.opt.DeveloperInstructions
	}
	return p
}

// fromServer handles one line the app-server printed.
func (t *translator) fromServer(line []byte) (out, send [][]byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var m rpcMsg
	if err := json.Unmarshal(line, &m); err != nil {
		t.logf("codex: skip malformed server line: %v", err)
		return nil, nil
	}
	var b batch
	switch {
	case m.Method != "" && len(m.ID) > 0:
		t.serverRequest(&b, m)
	case m.Method != "":
		t.notification(&b, m)
	case len(m.ID) > 0:
		t.response(&b, m)
	}
	return b.out, b.send
}

// readRateLimits asks for the current plan usage.
func (t *translator) readRateLimits(b *batch) {
	t.nextRL++
	b.sendRaw(marshal(obj{"id": fmt.Sprintf("%s%d", rateLimitIDPrefix, t.nextRL), "method": kindRateLimit}))
}

func (t *translator) response(b *batch, m rpcMsg) {
	var sid string
	if json.Unmarshal(m.ID, &sid) == nil && strings.HasPrefix(sid, rateLimitIDPrefix) {
		var r struct {
			RateLimits json.RawMessage `json:"rateLimits"`
		}
		if m.Error == nil && json.Unmarshal(m.Result, &r) == nil {
			t.limits.merge(r.RateLimits)
			t.emitRateLimit(b)
		}
		return
	}
	var id int64
	if json.Unmarshal(m.ID, &id) != nil {
		return
	}
	p, ok := t.reqs[id]
	if !ok {
		return
	}
	delete(t.reqs, id)
	if m.Error != nil {
		t.requestFailed(b, p, m.Error.Message)
		return
	}
	switch p.kind {
	case kindInit:
		b.sendRaw(marshal(obj{"method": "initialized"}))
		params := t.threadSettings()
		method := "thread/start"
		if t.opt.Resume && t.opt.ThreadID != "" {
			method = "thread/resume"
			params["threadId"] = t.opt.ThreadID
		}
		t.request(b, method, params, pendingReq{kind: kindThread})
	case kindThread:
		var r struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
			Model string `json:"model"`
			Cwd   string `json:"cwd"`
		}
		if json.Unmarshal(m.Result, &r) != nil || r.Thread.ID == "" {
			t.requestFailed(b, p, "the app-server answered without a thread id")
			return
		}
		t.threadID, t.model, t.cwd, t.ready = r.Thread.ID, r.Model, r.Cwd, true
		if t.cwd == "" {
			t.cwd = t.opt.Cwd
		}
		b.emit(obj{"type": "system", "subtype": "init", "session_id": t.threadID, "cwd": t.cwd, "model": t.model})
		// The app-server only pushes plan usage when it changes, so ask once
		// to have a value before the first turn ends.
		t.readRateLimits(b)
		t.startNext(b)
	case kindTurn:
		var r struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(m.Result, &r)
		t.setTurnID(b, r.Turn.ID)
	}
}

// requestFailed surfaces a failed request as an error result, so the owner
// sees why nothing happens.
func (t *translator) requestFailed(b *batch, p pendingReq, msg string) {
	switch p.kind {
	case kindInit, kindThread:
		t.failed = true
		t.result(b, "error_during_execution", true, "codex: "+p.kind+" failed: "+msg)
	case kindTurn:
		t.turnActive, t.turnID, t.interruptIt = false, "", false
		t.result(b, "error_during_execution", true, "codex: turn/start failed: "+msg)
		t.startNext(b)
	case kindSteer:
		// Not steerable right now: run it as the next turn instead.
		t.logf("codex: turn/steer failed, queueing: %s", msg)
		t.queue = append(t.queue, queued{content: p.input, replayed: true})
		if !t.turnActive {
			t.startNext(b)
		}
	default:
		t.logf("codex: %s failed: %s", p.kind, msg)
	}
}

func (t *translator) result(b *batch, subtype string, isErr bool, text string) {
	r := obj{"type": "result", "subtype": subtype, "is_error": isErr, "result": text, "session_id": t.threadID}
	if t.model != "" && t.contextWindow > 0 {
		r["modelUsage"] = obj{t.model: obj{"contextWindow": t.contextWindow}}
	}
	b.emit(r)
}

// setTurnID records the running turn's id (from the turn/start response or
// the turn/started notification, whichever comes first).
func (t *translator) setTurnID(b *batch, id string) {
	if id == "" || t.turnID != "" || t.turnEnded[id] {
		return
	}
	t.turnID = id
	t.turnActive = true
	if t.interruptIt {
		t.interruptIt = false
		t.interrupt(b)
	}
	// Messages that arrived while the turn was starting can steer it now.
	q := t.queue
	t.queue = nil
	for _, c := range q {
		t.userMessage(b, c.content, c.replayed)
	}
}

func (t *translator) startNext(b *batch) {
	if !t.ready || t.failed || t.turnActive || len(t.queue) == 0 {
		return
	}
	c := t.queue[0]
	t.queue = t.queue[1:]
	t.userMessage(b, c.content, c.replayed)
}

// fromClient handles one line the host wrote to stdin.
func (t *translator) fromClient(line []byte) (out, send [][]byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var l struct {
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
				Behavior string `json:"behavior"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		t.logf("codex: skip malformed stdin line: %v", err)
		return nil, nil
	}
	var b batch
	switch l.Type {
	case "user":
		t.userMessage(&b, l.Message.Content, false)
	case "control_request":
		if l.Request.Subtype == "interrupt" {
			t.interrupt(&b)
			b.emit(obj{"type": "control_response", "response": obj{"subtype": "success", "request_id": l.RequestID}})
		}
	case "control_response":
		t.approve(&b, l.Response.RequestID, l.Response.Response.Behavior == "allow")
	}
	return b.out, b.send
}

func (t *translator) userMessage(b *batch, content json.RawMessage, replayed bool) {
	if t.failed {
		t.result(b, "error_during_execution", true, "codex is not available: the session failed to start")
		return
	}
	// Before the thread exists, or while a turn is starting and its id is
	// unknown, the message waits.
	if !t.ready || (t.turnActive && t.turnID == "") {
		t.queue = append(t.queue, queued{content: content, replayed: replayed})
		return
	}
	input := userInput(content)
	if !replayed {
		b.emit(obj{"type": "user", "message": obj{"role": "user", "content": content}, "isReplay": true, "session_id": t.threadID})
	}
	if t.turnActive {
		t.request(b, "turn/steer", obj{"threadId": t.threadID, "expectedTurnId": t.turnID, "input": input},
			pendingReq{kind: kindSteer, input: content})
		return
	}
	params := obj{"threadId": t.threadID, "input": input}
	if t.opt.Effort != "" {
		params["effort"] = t.opt.Effort
	}
	t.turnActive, t.turnID, t.lastText = true, "", ""
	t.request(b, "turn/start", params, pendingReq{kind: kindTurn, input: content})
}

func (t *translator) interrupt(b *batch) {
	if !t.turnActive {
		return
	}
	if t.turnID == "" {
		t.interruptIt = true
		return
	}
	t.request(b, "turn/interrupt", obj{"threadId": t.threadID, "turnId": t.turnID}, pendingReq{kind: kindInterrupt})
}

// userInput converts Claude message content into app-server UserInput.
func userInput(content json.RawMessage) []obj {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return []obj{{"type": "text", "text": s, "text_elements": []any{}}}
	}
	var blocks []struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Source struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
			URL       string `json:"url"`
		} `json:"source"`
	}
	in := []obj{}
	if json.Unmarshal(content, &blocks) != nil {
		return in
	}
	for _, bl := range blocks {
		switch bl.Type {
		case "text":
			in = append(in, obj{"type": "text", "text": bl.Text, "text_elements": []any{}})
		case "image":
			switch {
			case bl.Source.Type == "base64":
				in = append(in, obj{"type": "image", "url": "data:" + bl.Source.MediaType + ";base64," + bl.Source.Data})
			case bl.Source.URL != "":
				in = append(in, obj{"type": "image", "url": bl.Source.URL})
			}
		}
	}
	return in
}

func (t *translator) approve(b *batch, id string, allow bool) {
	a, ok := t.approvals[id]
	if !ok {
		return
	}
	delete(t.approvals, id)
	var result any
	switch a.method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		d := "decline"
		if allow {
			d = "accept"
		}
		result = obj{"decision": d}
	case "item/permissions/requestApproval":
		if allow {
			result = obj{"permissions": a.requested, "scope": "turn"}
		} else {
			result = obj{"permissions": obj{}, "scope": "turn"}
		}
	}
	b.sendRaw(marshal(obj{"id": a.rpcID, "result": result}))
}

func (t *translator) serverRequest(b *batch, m rpcMsg) {
	var p struct {
		ItemID      string          `json:"itemId"`
		Command     string          `json:"command"`
		Cwd         string          `json:"cwd"`
		Reason      string          `json:"reason"`
		GrantRoot   string          `json:"grantRoot"`
		Permissions json.RawMessage `json:"permissions"`
	}
	_ = json.Unmarshal(m.Params, &p)
	ask := func(tool string, input obj, requested json.RawMessage) {
		t.nextAppr++
		fid := fmt.Sprintf("codex-req-%d", t.nextAppr)
		t.approvals[fid] = approval{rpcID: m.ID, method: m.Method, requested: requested}
		b.emit(obj{"type": "control_request", "request_id": fid, "request": obj{
			"subtype": "can_use_tool", "tool_name": tool, "display_name": tool, "input": input, "tool_use_id": p.ItemID}})
	}
	reply := func(result any) { b.sendRaw(marshal(obj{"id": m.ID, "result": result})) }
	switch m.Method {
	case "item/commandExecution/requestApproval":
		in := obj{"command": p.Command}
		if p.Cwd != "" {
			in["cwd"] = p.Cwd
		}
		if p.Reason != "" {
			in["reason"] = p.Reason
		}
		ask("Bash", in, nil)
	case "item/fileChange/requestApproval":
		in := obj{}
		if c, ok := t.changes[p.ItemID]; ok {
			in["changes"] = c
			in["file_path"] = firstPath(c)
		}
		if p.Reason != "" {
			in["reason"] = p.Reason
		}
		if p.GrantRoot != "" {
			in["grant_root"] = p.GrantRoot
		}
		ask("Edit", in, nil)
	case "item/permissions/requestApproval":
		in := obj{"permissions": p.Permissions}
		if p.Cwd != "" {
			in["cwd"] = p.Cwd
		}
		if p.Reason != "" {
			in["reason"] = p.Reason
		}
		ask("Permissions", in, p.Permissions)
	case "item/tool/requestUserInput":
		// There is no way to show these questions; an empty answer set lets
		// codex go on instead of hanging the turn.
		t.logf("codex: answering request_user_input with no answers")
		reply(obj{"answers": obj{}})
	case "mcpServer/elicitation/request":
		reply(obj{"action": "decline"})
	case "item/tool/call":
		reply(obj{"success": false, "contentItems": []obj{{"type": "inputText", "text": "milepost does not support dynamic tool calls"}}})
	default:
		t.logf("codex: unsupported server request %s", m.Method)
		b.sendRaw(marshal(obj{"id": m.ID, "error": obj{"code": -32601, "message": "unsupported by milepost: " + m.Method}}))
	}
}

func firstPath(changes json.RawMessage) string {
	var cs []struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(changes, &cs) == nil && len(cs) > 0 {
		return cs[0].Path
	}
	return ""
}

type item struct {
	ID               string          `json:"id"`
	Type             string          `json:"type"`
	Text             string          `json:"text"`
	Summary          []string        `json:"summary"`
	Command          string          `json:"command"`
	Cwd              string          `json:"cwd"`
	AggregatedOutput *string         `json:"aggregatedOutput"`
	ExitCode         *int            `json:"exitCode"`
	Status           string          `json:"status"`
	Changes          json.RawMessage `json:"changes"`
	Server           string          `json:"server"`
	Tool             string          `json:"tool"`
	Arguments        json.RawMessage `json:"arguments"`
	Result           json.RawMessage `json:"result"`
	Error            *rpcError       `json:"error"`
	Query            string          `json:"query"`
}

func (t *translator) notification(b *batch, m rpcMsg) {
	switch m.Method {
	case "turn/started":
		var p struct {
			ThreadID string `json:"threadId"`
			Turn     struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		// The app-server may announce turns of other threads; adopting one of
		// those ids would stall this thread's turn.
		if json.Unmarshal(m.Params, &p) == nil && t.ownThread(p.ThreadID) {
			t.setTurnID(b, p.Turn.ID)
		}
	case "item/started", "item/completed":
		var p struct {
			Item item `json:"item"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		if m.Method == "item/started" {
			t.itemStarted(b, p.Item)
		} else {
			t.itemCompleted(b, p.Item)
		}
	case "turn/completed":
		var p struct {
			Turn struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
					Info    any    `json:"codexErrorInfo"`
				} `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		if t.turnEnded[p.Turn.ID] {
			return
		}
		// A completion of an earlier turn must not end the one running now.
		if p.Turn.ID != "" && t.turnID != "" && p.Turn.ID != t.turnID {
			return
		}
		msg, info := "", any(nil)
		if p.Turn.Error != nil {
			msg, info = p.Turn.Error.Message, p.Turn.Error.Info
		}
		t.endTurn(b, p.Turn.ID, p.Turn.Status, msg, info)
	case "error":
		var p struct {
			Error struct {
				Message string `json:"message"`
				Info    any    `json:"codexErrorInfo"`
			} `json:"error"`
			ThreadID  string `json:"threadId"`
			TurnID    string `json:"turnId"`
			WillRetry bool   `json:"willRetry"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.WillRetry || !t.turnActive || !t.ownThread(p.ThreadID) {
			return
		}
		// Like turn/completed: an error of an earlier turn must not end the
		// one running now.
		if p.TurnID != "" && (t.turnEnded[p.TurnID] || (t.turnID != "" && p.TurnID != t.turnID)) {
			return
		}
		t.endTurn(b, p.TurnID, "failed", p.Error.Message, p.Error.Info)
	case "item/autoApprovalReview/completed":
		t.autoReview(b, m.Params)
	case "account/rateLimits/updated":
		var p struct {
			RateLimits json.RawMessage `json:"rateLimits"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			t.limits.merge(p.RateLimits)
			t.emitRateLimit(b)
		}
	case "thread/tokenUsage/updated":
		var p struct {
			ThreadID   string `json:"threadId"`
			TokenUsage *struct {
				Last *struct {
					InputTokens           int64 `json:"inputTokens"`
					CachedInputTokens     int64 `json:"cachedInputTokens"`
					CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
				} `json:"last"`
				ModelContextWindow int64 `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(m.Params, &p) != nil || !t.ownThread(p.ThreadID) || p.TokenUsage == nil || p.TokenUsage.Last == nil || t.model == "" {
			return
		}
		if p.TokenUsage.ModelContextWindow > 0 {
			t.contextWindow = p.TokenUsage.ModelContextWindow
		}
		// claude emits assistant events only inside a turn, and the store reads
		// one as "running" until a result arrives. The app-server also pushes
		// usage right after thread/resume (a restart), with no turn to end it,
		// which left the session stuck as running. The meter already shows
		// these numbers from the last turn's events.
		if !t.turnActive {
			return
		}
		// Use the last API call, not the thread total: the meter shows how full
		// the context window is now, and the total sums every call of every
		// turn, so it passes the window after a few turns.
		// The app-server splits cached input into read and write counts; the
		// existing meter calls those cache-read and cache-creation input.
		b.emit(obj{"type": "assistant", "session_id": t.threadID, "message": obj{
			"role": "assistant", "type": "message", "content": []obj{}, "model": t.model,
			"usage": obj{
				"input_tokens":                p.TokenUsage.Last.InputTokens,
				"cache_read_input_tokens":     p.TokenUsage.Last.CachedInputTokens,
				"cache_creation_input_tokens": p.TokenUsage.Last.CacheWriteInputTokens,
			},
		}})
	}
}

// ownThread reports whether a notification belongs to this session's thread.
// A missing id is accepted, as older notifications may not carry one.
func (t *translator) ownThread(id string) bool {
	return id == "" || t.threadID == "" || id == t.threadID
}

// endTurn emits the result of a turn. Whichever of turn/completed and a final
// error notification comes first ends it; the other is ignored.
func (t *translator) endTurn(b *batch, id, status, errMsg string, errInfo any) {
	if id == "" {
		id = t.turnID
	}
	if id != "" {
		t.turnEnded[id] = true
	}
	switch {
	case status == "completed":
		t.result(b, "success", false, t.lastText)
	case errMsg != "":
		t.result(b, "error_during_execution", true, errMsg)
	case status == "interrupted":
		t.result(b, "error_during_execution", true, "Interrupted")
	default:
		t.result(b, "error_during_execution", true, "The turn "+status)
	}
	t.turnActive, t.turnID, t.interruptIt, t.lastText = false, "", false, ""
	// Approvals the turn left unanswered cannot be answered any more: the
	// app-server dropped them with the turn. The cards stay in the timeline
	// (a result after them makes them non-pending), but an answer sends nothing.
	clear(t.approvals)
	if errInfo == "usageLimitExceeded" {
		// The update that says the limit was reached may not have arrived
		// yet, and the reset time comes from it.
		t.readRateLimits(b)
	}
	t.startNext(b)
}

func (t *translator) assistant(b *batch, block obj) {
	b.emit(obj{"type": "assistant", "session_id": t.threadID, "message": obj{
		"role": "assistant", "type": "message", "content": []obj{block}}})
}

func (t *translator) toolResult(b *batch, id string, content string, isErr bool) {
	b.emit(obj{"type": "user", "session_id": t.threadID, "message": obj{"role": "user", "content": []obj{{
		"type": "tool_result", "tool_use_id": id, "content": content, "is_error": isErr}}}})
}

// toolUse maps an item to the Claude tool it looks like. ok is false for
// items that are not tool calls.
func toolUse(it item) (name string, input obj, ok bool) {
	switch it.Type {
	case "commandExecution":
		in := obj{"command": it.Command}
		if it.Cwd != "" {
			in["cwd"] = it.Cwd
		}
		return "Bash", in, true
	case "fileChange":
		in := obj{"changes": json.RawMessage(it.Changes)}
		if len(it.Changes) == 0 {
			in["changes"] = []any{}
		}
		in["file_path"] = firstPath(it.Changes)
		return "Edit", in, true
	case "mcpToolCall":
		var args any = obj{}
		if len(it.Arguments) > 0 {
			args = it.Arguments
		}
		return "mcp__" + it.Server + "__" + it.Tool, obj{"arguments": args}, true
	case "webSearch":
		return "WebSearch", obj{"query": it.Query}, true
	}
	return "", nil, false
}

func (t *translator) itemStarted(b *batch, it item) {
	if it.Type == "fileChange" && len(it.Changes) > 0 {
		t.changes[it.ID] = it.Changes
	}
	if it.Type == "commandExecution" && it.Command != "" {
		t.commands[it.ID] = it.Command
	}
	name, input, ok := toolUse(it)
	if !ok || t.started[it.ID] {
		return
	}
	t.started[it.ID] = true
	t.assistant(b, obj{"type": "tool_use", "id": it.ID, "name": name, "input": input})
}

func (t *translator) itemCompleted(b *batch, it item) {
	switch it.Type {
	case "agentMessage":
		if strings.TrimSpace(it.Text) == "" {
			return
		}
		t.lastText = it.Text
		t.assistant(b, obj{"type": "text", "text": it.Text})
		return
	case "reasoning":
		s := strings.TrimSpace(strings.Join(it.Summary, "\n\n"))
		if s != "" {
			t.assistant(b, obj{"type": "thinking", "thinking": s, "signature": ""})
		}
		return
	}
	if _, _, ok := toolUse(it); !ok {
		return
	}
	// An item that completes without a started notification still shows up.
	t.itemStarted(b, it)
	content, isErr := "", false
	switch it.Type {
	case "commandExecution":
		if it.AggregatedOutput != nil {
			content = *it.AggregatedOutput
		}
		isErr = (it.ExitCode != nil && *it.ExitCode != 0) || it.Status == "failed" || it.Status == "declined"
		if it.Status == "declined" && content == "" {
			content = "The user denied this tool call."
		}
	case "fileChange":
		content = summarizeChanges(it.Changes)
		isErr = it.Status == "failed" || it.Status == "declined"
		if it.Status == "declined" {
			content = "The user denied this tool call."
		}
	case "mcpToolCall":
		content, isErr = mcpOutput(it)
	case "webSearch":
		content = "Searched: " + it.Query
	}
	t.toolResult(b, it.ID, content, isErr)
}

// autoReview shows the verdict of Codex's own reviewer in the timeline. In
// auto-review mode the reviewer decides inside Codex and no approval request
// reaches milepost, so without this note a denial leaves no trace. The payload is
// marked unstable by Codex: every field is optional and unknown ones are
// ignored, and a payload without a status or a rationale shows nothing.
func (t *translator) autoReview(b *batch, params json.RawMessage) {
	var p struct {
		ThreadID     string          `json:"threadId"`
		TargetItemID string          `json:"targetItemId"`
		Action       json.RawMessage `json:"action"`
		Review       struct {
			Status    string `json:"status"`
			RiskLevel string `json:"riskLevel"`
			Rationale string `json:"rationale"`
		} `json:"review"`
	}
	if json.Unmarshal(params, &p) != nil || !t.ownThread(p.ThreadID) {
		return
	}
	status, rationale := strings.TrimSpace(p.Review.Status), strings.TrimSpace(p.Review.Rationale)
	if status == "" && rationale == "" {
		return
	}
	cmd := t.commands[p.TargetItemID]
	if cmd == "" {
		var a struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(p.Action, &a) == nil {
			cmd = a.Command
		}
	}
	head := "Auto review"
	if status != "" {
		head += ": " + status
	}
	if p.Review.RiskLevel != "" {
		head += " (risk: " + p.Review.RiskLevel + ")"
	}
	lines := []string{head}
	if cmd != "" {
		lines = append(lines, "Command: `"+cmd+"`")
	}
	if rationale != "" {
		lines = append(lines, rationale)
	}
	t.assistant(b, obj{"type": "text", "text": strings.Join(lines, "\n\n")})
}

func summarizeChanges(raw json.RawMessage) string {
	var cs []struct {
		Path string `json:"path"`
		Kind struct {
			Type string `json:"type"`
		} `json:"kind"`
	}
	if json.Unmarshal(raw, &cs) != nil || len(cs) == 0 {
		return "No file changes."
	}
	lines := make([]string, 0, len(cs))
	for _, c := range cs {
		lines = append(lines, c.Kind.Type+" "+c.Path)
	}
	return strings.Join(lines, "\n")
}

func mcpOutput(it item) (string, bool) {
	if it.Error != nil {
		return it.Error.Message, true
	}
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(it.Result, &r) == nil && len(r.Content) > 0 {
		var parts []string
		for _, c := range r.Content {
			if c.Type == "text" {
				parts = append(parts, c.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), it.Status == "failed"
		}
	}
	if len(it.Result) > 0 && string(it.Result) != "null" {
		return string(it.Result), it.Status == "failed"
	}
	return "", it.Status == "failed"
}
