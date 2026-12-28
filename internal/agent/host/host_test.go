package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/agent/stubclaude/stubbin"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

// stubPath is the stub claude, built without -race by TestMain (see package
// stubbin for why it is not a copy of the test binary).
var stubPath string

const stateEventsEnv = "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS"

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fuda-host-stub-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if stubPath, err = stubbin.Build(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Keep the tests fast: the real backoff starts at 1s.
	backoffStart = 20 * time.Millisecond
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fakeServer implements the four host endpoints in memory.
type fakeServer struct {
	t    *testing.T
	info model.AgentHostInfo

	mu          sync.Mutex
	events      map[int64]model.AgentEvent
	uploads     int
	failUploads int
	gone        bool
	refuse      int    // every request gets this status
	spoolSeq    string // spool_seq of the last start parameter request
	replaced    bool   // a newer host took over: poll and upload answer 409
	finished    bool
	pending     []model.AgentCommand
	acked       []string
	failed      map[string]string // command id -> reason
	nextCmd     int
	wake        chan struct{}
	// images holds what the host uploaded or the test seeded, by id.
	images     map[string][]byte
	failImages bool // uploads fail with a 500
	// uploadGate, when set, holds every image upload until it is closed.
	uploadGate chan struct{}
}

func newFakeServer(t *testing.T, info model.AgentHostInfo) (*fakeServer, *client.Client) {
	f := &fakeServer{t: t, info: info, events: map[int64]model.AgentEvent{}, wake: make(chan struct{}),
		images: map[string][]byte{}}
	mux := http.NewServeMux()
	const base = "/api/v1/agent-sessions/{sid}"
	mux.HandleFunc("GET "+base+"/host", f.hostInfo)
	mux.HandleFunc("POST "+base+"/events", f.postEvents)
	mux.HandleFunc("GET "+base+"/commands", f.poll)
	mux.HandleFunc("POST "+base+"/commands/{cid}/ack", f.ack)
	mux.HandleFunc("POST "+base+"/commands/{cid}/fail", f.fail)
	mux.HandleFunc("POST "+base+"/images", f.postImage)
	mux.HandleFunc("GET "+base+"/images/{id}", f.getImage)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		refuse := f.refuse
		f.mu.Unlock()
		if refuse != 0 {
			http.Error(w, "refused", refuse)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return f, client.New(ts.URL, "agent-host", "tok")
}

func (f *fakeServer) isGone() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gone
}

func (f *fakeServer) hostInfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.spoolSeq = r.URL.Query().Get("spool_seq")
	f.mu.Unlock()
	if f.isGone() {
		http.Error(w, "gone", http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(f.info)
}

func (f *fakeServer) postEvents(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Events []model.AgentEvent `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		http.Error(w, "gone", http.StatusNotFound)
		return
	}
	if f.replaced {
		http.Error(w, "replaced", http.StatusConflict)
		return
	}
	f.uploads++
	if f.uploads <= f.failUploads {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	n := 0
	for _, e := range body.Events {
		if _, ok := f.events[e.Seq]; !ok {
			f.events[e.Seq] = e
			n++
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]int{"inserted": n})
}

func (f *fakeServer) poll(w http.ResponseWriter, r *http.Request) {
	wait, err := time.ParseDuration(r.URL.Query().Get("wait"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	deadline := time.After(wait)
	for {
		f.mu.Lock()
		switch {
		case f.gone:
			f.mu.Unlock()
			http.Error(w, "gone", http.StatusNotFound)
			return
		case f.finished:
			f.mu.Unlock()
			http.Error(w, "finished", http.StatusGone)
			return
		case f.replaced:
			f.mu.Unlock()
			http.Error(w, "replaced", http.StatusConflict)
			return
		}
		if len(f.pending) > 0 {
			cmds := f.pending
			f.pending = nil
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"commands": cmds})
			return
		}
		wake := f.wake
		f.mu.Unlock()
		select {
		case <-wake:
		case <-deadline:
			_ = json.NewEncoder(w).Encode(map[string]any{"commands": []any{}})
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (f *fakeServer) ack(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.acked = append(f.acked, r.PathValue("cid"))
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeServer) fail(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	if f.failed == nil {
		f.failed = map[string]string{}
	}
	f.failed[r.PathValue("cid")] = body.Reason
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeServer) failedReason(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failed[id]
}

func (f *fakeServer) postImage(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	if f.uploadGate != nil {
		<-f.uploadGate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failImages {
		http.Error(w, "no space", http.StatusInternalServerError)
		return
	}
	id := fmt.Sprintf("up%d.png", len(f.images)+1)
	f.images[id] = data
	_ = json.NewEncoder(w).Encode(client.ImageInfo{ID: id, MediaType: "image/png", Size: len(data)})
}

func (f *fakeServer) getImage(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	data, ok := f.images[r.PathValue("id")]
	f.mu.Unlock()
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(data)
}

func (f *fakeServer) kick() {
	close(f.wake)
	f.wake = make(chan struct{})
}

func (f *fakeServer) push(kind string, line []byte) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextCmd++
	id := fmt.Sprintf("c%d", f.nextCmd)
	f.pending = append(f.pending, model.AgentCommand{ID: id, Kind: kind, Line: line})
	f.kick()
	return id
}

func (f *fakeServer) setReplaced() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaced = true
	f.kick()
}

// setRefuse makes every request from now on fail with the status, and ends the
// poll that is waiting.
func (f *fakeServer) setRefuse(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = status
	f.pending = append(f.pending, model.AgentCommand{ID: "noop", Kind: "noop"})
	f.kick()
}

func (f *fakeServer) setGone() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gone = true
	f.kick()
}

// sorted returns the stored events in seq order.
func (f *fakeServer) sorted() []model.AgentEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]model.AgentEvent, 0, len(f.events))
	for _, e := range f.events {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b model.AgentEvent) int { return int(a.Seq - b.Seq) })
	return out
}

func (f *fakeServer) ackedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.acked...)
}

// waitEvent waits until an event matches and returns its index in sorted().
func (f *fakeServer) waitEvent(match func(model.AgentEvent) bool) (int, []model.AgentEvent) {
	f.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		evs := f.sorted()
		if i := slices.IndexFunc(evs, match); i >= 0 {
			return i, evs
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no matching event in %s", kinds(f.sorted()))
	return -1, nil
}

func isType(source, typ string) func(model.AgentEvent) bool {
	return func(e model.AgentEvent) bool { return e.Source == source && e.Type == typ }
}

func isState(state string) func(model.AgentEvent) bool {
	return func(e model.AgentEvent) bool {
		if e.Type != "system/session_state_changed" {
			return false
		}
		p, err := stream.Parse(e.Payload)
		return err == nil && p.State == state
	}
}

func kinds(evs []model.AgentEvent) string {
	var b strings.Builder
	for _, e := range evs {
		fmt.Fprintf(&b, "%d:%s/%s ", e.Seq, e.Source, e.Type)
	}
	return b.String()
}

func newInfo(prompt string) model.AgentHostInfo {
	return model.AgentHostInfo{
		ConversationID: "22222222-2222-4222-8222-222222222222",
		PermissionMode: "auto",
		Prompt:         prompt,
	}
}

type running struct {
	done chan struct{}
	err  error
}

// startHostObservingWrites starts a host like startHost and returns a channel
// that receives when the host is about to write the big (over 1 MiB) message
// to claude's stdin. That write blocks (STUB-DEAF), so the receive says the
// host reached it without a guess about how long that takes.
func startHostObservingWrites(t *testing.T, c *client.Client, mod func(*Config)) (*running, <-chan struct{}) {
	t.Helper()
	writing := make(chan struct{}, 1)
	dir := t.TempDir()
	writeObservers.Store(dir, func(n int) {
		if n > 1<<20 {
			writing <- struct{}{}
		}
	})
	t.Cleanup(func() { writeObservers.Delete(dir) })
	return startHost(t, c, func(cfg *Config) {
		cfg.SpoolDir = dir
		if mod != nil {
			mod(cfg)
		}
	}), writing
}

func waitWrite(t *testing.T, writing <-chan struct{}) {
	t.Helper()
	select {
	case <-writing:
	case <-time.After(30 * time.Second):
		t.Fatal("the host never started writing the big message")
	}
}

func startHost(t *testing.T, c *client.Client, mod func(*Config)) *running {
	t.Helper()
	exe := stubPath
	cfg := Config{
		SessionID:  "S1",
		Client:     c,
		ClaudeArgv: []string{exe},
		// Production hosts set the state variable through AgentEnv. Tests of
		// the fallback without it remove it in mod.
		Env:         append(os.Environ(), stateEventsEnv+"=1"),
		SpoolDir:    t.TempDir(),
		IdleTimeout: time.Hour,
		Logf:        t.Logf,
	}
	if mod != nil {
		mod(&cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{done: make(chan struct{})}
	go func() { r.err = Run(ctx, cfg); close(r.done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(15 * time.Second):
		}
	})
	return r
}

func (r *running) wait(t *testing.T, within time.Duration) error {
	t.Helper()
	select {
	case <-r.done:
		return r.err
	case <-time.After(within):
		t.Fatalf("host still running after %v", within)
	}
	return nil
}

func checkContiguous(t *testing.T, evs []model.AgentEvent) {
	t.Helper()
	for i, e := range evs {
		if e.Seq != int64(i+1) {
			t.Fatalf("seq %d at index %d: %s", e.Seq, i, kinds(evs))
		}
	}
}

func TestClaudeArgs(t *testing.T) {
	t.Parallel()
	base := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--replay-user-messages", "--permission-prompts", "host", "--permission-prompt-tool", "stdio"}
	got := ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", PermissionMode: "auto"}, "")
	want := append(slices.Clone(base), "--permission-mode", "auto", "--session-id", "u1")
	if !slices.Equal(got, want) {
		t.Errorf("new session args = %q", got)
	}
	got = ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", Resume: true, Model: "opus", Effort: "high"}, "")
	want = append(slices.Clone(base), "--resume", "u1", "--model", "opus", "--effort", "high")
	if !slices.Equal(got, want) {
		t.Errorf("resume args = %q", got)
	}
}

func TestClaudeArgsRewind(t *testing.T) {
	t.Parallel()
	rw := &model.AgentRewind{ResumeAt: "keep-1", DropsTurn: "drop-1"}
	got := strings.Join(ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", Resume: true, Rewind: rw}, ""), "\x00")
	if !strings.Contains(got, "--resume\x00u1\x00--resume-session-at\x00keep-1\x00--resume-drops-turn\x00drop-1") {
		t.Errorf("rewind args = %q", got)
	}
	// Without a resume there is no conversation to cut.
	got = strings.Join(ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", Rewind: rw}, ""), "\x00")
	if strings.Contains(got, "--resume-session-at") {
		t.Errorf("new session args = %q", got)
	}
}

func TestClaudeArgsPluginDir(t *testing.T) {
	t.Parallel()
	for _, resume := range []bool{false, true} {
		got := ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", Resume: resume}, "/spool/plugin/s1")
		if !strings.Contains(strings.Join(got, "\x00"), "--plugin-dir\x00/spool/plugin/s1") {
			t.Errorf("resume=%v: args lack --plugin-dir: %q", resume, got)
		}
	}
	if got := ClaudeArgs(client.AgentHostInfo{ConversationID: "u1"}, ""); slices.Contains(got, "--plugin-dir") {
		t.Errorf("no plugin dir, args = %q", got)
	}
}

func TestClaudeArgsChat(t *testing.T) {
	t.Parallel()
	tools := []string{"Edit", "Write", "NotebookEdit"}
	for _, resume := range []bool{false, true} {
		got := ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", Resume: resume, PermissionMode: "manual",
			AppendSystemPrompt: "P", DisallowedTools: tools,
			AllowedTools: []string{"mcp__fuda__get_task", "mcp__plugin_fuda_fuda__get_task"}}, "")
		joined := strings.Join(got, "\x00")
		if !strings.Contains(joined, "--append-system-prompt\x00P") {
			t.Errorf("resume=%v: args lack --append-system-prompt P: %q", resume, got)
		}
		if !strings.Contains(joined, "--disallowedTools\x00Edit,Write,NotebookEdit") {
			t.Errorf("resume=%v: args lack --disallowedTools: %q", resume, got)
		}
		if !strings.Contains(joined, "--allowedTools\x00mcp__fuda__get_task,mcp__plugin_fuda_fuda__get_task") {
			t.Errorf("resume=%v: args lack --allowedTools: %q", resume, got)
		}
	}
	got := ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", PermissionMode: "manual"}, "")
	if slices.Contains(got, "--append-system-prompt") || slices.Contains(got, "--disallowedTools") || slices.Contains(got, "--allowedTools") {
		t.Errorf("task session args = %q", got)
	}
}

func TestHostInjectsPlugin(t *testing.T) {
	t.Parallel()
	for _, inject := range []bool{true, false} {
		info := newInfo("hello")
		info.InjectPlugin = inject
		f, c := newFakeServer(t, info)
		dir := t.TempDir()
		r := startHost(t, c, func(cfg *Config) {
			cfg.SpoolDir = dir
			cfg.Binary, cfg.URL, cfg.Token = "/bin/milepost", "http://srv", "tok"
		})
		f.waitEvent(isType("claude", "system/init"))
		f.push("stop", nil)
		if err := r.wait(t, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		var argv []string
		for _, e := range f.sorted() {
			if e.Type == "host/start" {
				var p struct{ Argv []string }
				if err := json.Unmarshal(e.Payload, &p); err != nil {
					t.Fatal(err)
				}
				argv = p.Argv
			}
		}
		want := filepath.Join(dir, "plugin", "S1")
		if got := slices.Contains(argv, "--plugin-dir"); got != inject {
			t.Errorf("inject=%v: argv = %q", inject, argv)
		}
		_, err := os.Stat(filepath.Join(want, "scripts", "milepost"))
		if (err == nil) != inject {
			t.Errorf("inject=%v: wrapper stat = %v", inject, err)
		}
		if inject && !slices.Contains(argv, want) {
			t.Errorf("argv lacks plugin dir %s: %q", want, argv)
		}
	}
}

func TestHostUploadsEventsInOrder(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	// Like real claude, the stub prints system/init only after the first
	// message. Without this flag init is printed at startup and races the
	// host's write of the prompt, so the order of events 2 and 3 is not fixed.
	r := startHost(t, c, func(cfg *Config) { cfg.ClaudeArgv = append(cfg.ClaudeArgv, "--init-after-first-message") })
	f.waitEvent(isState("idle"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := f.sorted()
	checkContiguous(t, evs)
	if evs[0].Source != "host" || evs[0].Type != "host/start" {
		t.Errorf("first event = %s", kinds(evs[:1]))
	}
	if evs[1].Source != "owner" || evs[1].Type != "user" {
		t.Errorf("second event (the prompt) = %s", kinds(evs[:2]))
	}
	for _, e := range evs {
		if e.Source != "claude" {
			continue
		}
		p, err := stream.Parse(e.Payload)
		if err != nil {
			t.Fatalf("seq %d payload: %v", e.Seq, err)
		}
		if !stream.Keep(p) || stream.Kind(p) != e.Type {
			t.Errorf("seq %d: kept %v, type %q vs %q", e.Seq, stream.Keep(p), e.Type, stream.Kind(p))
		}
	}
	if !slices.ContainsFunc(evs, isType("claude", "system/init")) || !slices.ContainsFunc(evs, isType("claude", "result/success")) {
		t.Errorf("events = %s", kinds(evs))
	}
}

func TestHostRecordsOwnerEvents(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	r := startHost(t, c, nil)
	f.waitEvent(isState("idle"))

	msgID := f.push("message", stream.UserMessage("STUB-APPROVE now"))
	i, _ := f.waitEvent(func(e model.AgentEvent) bool {
		return e.Source == "owner" && e.Type == "user" && strings.Contains(string(e.Payload), "STUB-APPROVE")
	})
	j, evs := f.waitEvent(isType("claude", "control_request/can_use_tool"))
	if i > j {
		t.Fatalf("owner message after the reply: %s", kinds(evs))
	}
	// The reply to the message (its replay first) comes after the owner event.
	if k := slices.IndexFunc(evs, func(e model.AgentEvent) bool {
		return e.Source == "claude" && e.Type == "user" && strings.Contains(string(e.Payload), "STUB-APPROVE")
	}); k < i {
		t.Fatalf("replay at %d before owner event at %d: %s", k, i, kinds(evs))
	}
	p, _ := stream.Parse(evs[j].Payload)

	ansID := f.push("answer", stream.ControlResponse(p.RequestID, stream.Answer{Behavior: "allow"}))
	f.waitEvent(isType("owner", "control_response"))
	_, evs = f.waitEvent(isType("claude", "result/success"))
	if n := len(slices.DeleteFunc(slices.Clone(evs), func(e model.AgentEvent) bool { return !isType("owner", "control_response")(e) })); n != 1 {
		t.Errorf("owner control_response events = %d", n)
	}
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	acked := f.ackedIDs()
	if !slices.Contains(acked, msgID) || !slices.Contains(acked, ansID) {
		t.Errorf("acked = %v", acked)
	}
	checkContiguous(t, f.sorted())
}

func TestHostResendsAfterServerFailure(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	f.failUploads = 3
	r := startHost(t, c, nil)
	f.waitEvent(isState("idle"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := f.sorted()
	checkContiguous(t, evs)
	if evs[len(evs)-1].Type != "host/exit" {
		t.Errorf("last event = %s", kinds(evs[len(evs)-1:]))
	}
}

func TestHostExitsWhenSessionGone(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	r := startHost(t, c, nil)
	f.waitEvent(isState("idle"))
	f.setGone()
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
}

// A host that the server replaced ends claude, and neither uploads nor spools
// anything more: its successor owns the session's events.
func TestHostExitsWhenReplaced(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	spool := t.TempDir()
	r := startHost(t, c, func(cfg *Config) { cfg.SpoolDir = spool })
	f.waitEvent(isState("idle"))
	before, err := os.ReadFile(filepath.Join(spool, "S1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	f.setReplaced()
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	for _, e := range f.sorted() {
		if e.Type == "host/exit" {
			t.Errorf("the replaced host uploaded %s", e.Type)
		}
	}
	after, err := os.ReadFile(filepath.Join(spool, "S1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) && strings.Contains(string(after[len(before):]), "host/exit") {
		t.Errorf("the replaced host spooled host/exit")
	}
}

func TestHostStopCommand(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	r := startHost(t, c, nil)
	f.waitEvent(isState("idle"))
	id := f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := f.sorted()
	last := evs[len(evs)-1]
	var exit struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(last.Payload, &exit); err != nil || last.Type != "host/exit" || exit.Code == nil || *exit.Code != 0 {
		t.Fatalf("last event = %s %s", kinds(evs[len(evs)-1:]), last.Payload)
	}
	if !slices.Contains(f.ackedIDs(), id) {
		t.Error("stop not acked")
	}
}

func TestHostIdleTimeout(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	r := startHost(t, c, func(cfg *Config) { cfg.IdleTimeout = 200 * time.Millisecond })
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	i, evs := f.waitEvent(isType("host", "host/exit"))
	if idle := slices.IndexFunc(evs, isState("idle")); idle < 0 || idle > i {
		t.Errorf("events = %s", kinds(evs))
	}
}

// Without session_state_changed events the idle timeout starts on the result
// that ends a turn.
func TestHostIdleTimeoutWithoutStateEvents(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	r := startHost(t, c, func(cfg *Config) {
		cfg.IdleTimeout = 200 * time.Millisecond
		cfg.Env = slices.DeleteFunc(slices.Clone(cfg.Env), func(kv string) bool {
			return strings.HasPrefix(kv, stateEventsEnv+"=")
		})
	})
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	_, evs := f.waitEvent(isType("host", "host/exit"))
	if slices.IndexFunc(evs, isState("idle")) >= 0 {
		t.Errorf("stub emitted state events without the variable: %s", kinds(evs))
	}
}

func TestHostHandlesHugeLine(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("STUB-HUGE"))
	r := startHost(t, c, nil)
	_, evs := f.waitEvent(isState("idle"))
	huge := slices.IndexFunc(evs, func(e model.AgentEvent) bool {
		return e.Type == "user" && e.Source == "claude" && strings.Contains(string(e.Payload), "bytes omitted")
	})
	if huge < 0 {
		t.Fatalf("no truncated tool result in %s", kinds(evs))
	}
	if n := len(evs[huge].Payload); n > 256<<10 {
		t.Errorf("uploaded payload is %d bytes", n)
	}
	// The host is still working after the huge line.
	f.push("message", stream.UserMessage("after"))
	f.waitEvent(func(e model.AgentEvent) bool {
		return e.Type == "assistant" && strings.Contains(string(e.Payload), "Stub reply to: after")
	})
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestHostStartFailure(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	r := startHost(t, c, func(cfg *Config) { cfg.ClaudeArgv = []string{"/nonexistent/claude"} })
	if err := r.wait(t, 15*time.Second); err == nil {
		t.Fatal("Run = nil, want an error")
	}
	_, evs := f.waitEvent(isType("host", "host/exit"))
	exit := evs[len(evs)-1]
	var p struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(exit.Payload, &p); err != nil || p.Message == "" {
		t.Errorf("host/exit payload = %s", exit.Payload)
	}
}

func TestHostResumeContinuesSeq(t *testing.T) {
	t.Parallel()
	info := newInfo("must not be sent")
	info.Resume = true
	info.LastSeq = 7
	f, c := newFakeServer(t, info)
	r := startHost(t, c, nil)
	_, evs := f.waitEvent(isType("claude", "system/init"))
	if evs[0].Seq != 8 || evs[0].Type != "host/start" {
		t.Fatalf("events = %s", kinds(evs))
	}
	f.push("message", stream.UserMessage("go on"))
	f.waitEvent(func(e model.AgentEvent) bool {
		return e.Type == "assistant" && strings.Contains(string(e.Payload), "Resumed "+info.ConversationID)
	})
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.sorted() {
		if strings.Contains(string(e.Payload), "must not be sent") {
			t.Errorf("prompt sent on resume: seq %d", e.Seq)
		}
	}
}

func TestHostUploadsSpoolLeftovers(t *testing.T) {
	t.Parallel()
	// An earlier host recorded seq 1 to 3 but the server only got 1.
	info := newInfo("")
	info.Resume = true
	info.LastSeq = 1
	f, c := newFakeServer(t, info)
	dir := t.TempDir()
	var spool []byte
	for seq := int64(1); seq <= 3; seq++ {
		b, _ := json.Marshal(model.AgentEvent{SessionID: "S1", Seq: seq, Source: "host", Type: "host/warning",
			Payload: json.RawMessage(fmt.Sprintf(`{"message":"old %d"}`, seq))})
		spool = append(append(spool, b...), '\n')
	}
	if err := os.WriteFile(dir+"/S1.jsonl", spool, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startHost(t, c, func(cfg *Config) { cfg.SpoolDir = dir })
	f.waitEvent(isType("claude", "system/init"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	if f.spoolSeq != "3" {
		t.Errorf("the host reported spool_seq %q, want 3", f.spoolSeq)
	}
	evs := f.sorted()
	if len(evs) < 3 || evs[0].Seq != 2 || evs[1].Seq != 3 || evs[2].Seq != 4 || evs[2].Type != "host/start" {
		t.Fatalf("events = %s", kinds(evs))
	}
}

func TestHostDropsAcknowledgedSpoolLines(t *testing.T) {
	t.Parallel()
	// The server has seq 1 and 2; the spool also holds 3, which it lacks.
	info := newInfo("")
	info.Resume = true
	info.LastSeq = 2
	f, c := newFakeServer(t, info)
	dir := t.TempDir()
	var spool []byte
	for seq := int64(1); seq <= 3; seq++ {
		b, _ := json.Marshal(model.AgentEvent{SessionID: "S1", Seq: seq, Source: "host", Type: "host/warning",
			Payload: json.RawMessage(fmt.Sprintf(`{"message":"old %d"}`, seq))})
		spool = append(append(spool, b...), '\n')
	}
	if err := os.WriteFile(dir+"/S1.jsonl", spool, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startHost(t, c, func(cfg *Config) { cfg.SpoolDir = dir })
	f.waitEvent(isType("claude", "system/init"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := f.sorted()
	if len(evs) < 2 || evs[0].Seq != 3 || evs[1].Seq != 4 || evs[1].Type != "host/start" {
		t.Fatalf("events = %s", kinds(evs))
	}
	b, err := os.ReadFile(dir + "/S1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for l := range strings.SplitSeq(strings.TrimSuffix(string(b), "\n"), "\n") {
		var e model.AgentEvent
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("spool line %q: %v", l, err)
		}
		seqs = append(seqs, e.Seq)
	}
	if len(seqs) < 2 || seqs[0] != 3 || seqs[1] != 4 {
		t.Errorf("spool seqs = %v, want 3, 4, ...", seqs)
	}
	if _, err := os.Stat(dir + "/S1.jsonl.tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary spool left behind: %v", err)
	}
}

func TestHostStopWhileStdinBlocked(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("STUB-DEAF"))
	r, writing := startHostObservingWrites(t, c, func(cfg *Config) { cfg.StopGrace = 300 * time.Millisecond })
	f.waitEvent(isState("running"))
	// The stub takes one more line, then its stdin fills up and the host's
	// write of the big message blocks.
	one := f.push("message", stream.UserMessage("one"))
	for !slices.Contains(f.ackedIDs(), one) {
		time.Sleep(10 * time.Millisecond)
	}
	big := f.push("message", stream.UserMessage(strings.Repeat("y", 4<<20)))
	waitWrite(t, writing)
	stop := f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	acked := f.ackedIDs()
	if !slices.Contains(acked, stop) || slices.Contains(acked, big) {
		t.Errorf("acked = %v (stop %s, big %s)", acked, stop, big)
	}
	_, evs := f.waitEvent(isType("host", "host/exit"))
	if strings.Contains(kinds(evs), "owner/user") && slices.ContainsFunc(evs, func(e model.AgentEvent) bool {
		return e.Source == "owner" && len(e.Payload) > 1<<20
	}) {
		t.Error("the unwritten message was recorded as an owner event")
	}
}

func TestHostResumesFromSpooledClaudeEvent(t *testing.T) {
	t.Parallel()
	// The last host saw claude's system/init but died before uploading it:
	// claude knows the session ID, so the new host must resume.
	info := newInfo("send me once")
	info.LastSeq = 2
	f, c := newFakeServer(t, info)
	dir := t.TempDir()
	init, _ := json.Marshal(model.AgentEvent{SessionID: "S1", Seq: 3, Source: "claude", Type: "system/init",
		Payload: json.RawMessage(`{"type":"system","subtype":"init"}`)})
	if err := os.WriteFile(dir+"/S1.jsonl", append(init, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	r := startHost(t, c, func(cfg *Config) { cfg.SpoolDir = dir })
	f.waitEvent(func(e model.AgentEvent) bool { return e.Type == "host/start" })
	f.push("message", stream.UserMessage("go on"))
	f.waitEvent(func(e model.AgentEvent) bool {
		return e.Type == "assistant" && strings.Contains(string(e.Payload), "Resumed "+info.ConversationID)
	})
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.sorted() {
		if strings.Contains(string(e.Payload), "send me once") {
			t.Errorf("prompt sent again: seq %d %s", e.Seq, e.Type)
		}
		if e.Type == "host/start" && !strings.Contains(string(e.Payload), `"--resume"`) {
			t.Errorf("host/start without --resume: %s", e.Payload)
		}
	}
}

func TestHostRepairsTornSpool(t *testing.T) {
	t.Parallel()
	info := newInfo("")
	info.Resume = true
	f, c := newFakeServer(t, info)
	dir := t.TempDir()
	whole, _ := json.Marshal(model.AgentEvent{SessionID: "S1", Seq: 1, Source: "host", Type: "host/warning",
		Payload: json.RawMessage(`{"message":"whole"}`)})
	torn, _ := json.Marshal(model.AgentEvent{SessionID: "S1", Seq: 2, Source: "host", Type: "host/warning",
		Payload: json.RawMessage(`{"message":"torn"}`)})
	spool := append(append(whole, '\n'), torn[:len(torn)/2]...)
	if err := os.WriteFile(dir+"/S1.jsonl", spool, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startHost(t, c, func(cfg *Config) { cfg.SpoolDir = dir })
	f.waitEvent(isType("claude", "system/init"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := f.sorted()
	if len(evs) < 2 || evs[0].Seq != 1 || evs[1].Seq != 2 || evs[1].Type != "host/start" {
		t.Fatalf("events = %s", kinds(evs))
	}
	// Every line after the torn one is whole again.
	b, err := os.ReadFile(dir + "/S1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) < 4 || lines[1] != string(torn[:len(torn)/2]) {
		t.Fatalf("spool lines = %d, second %q", len(lines), lines[1])
	}
	for i, l := range lines[2:] {
		var e model.AgentEvent
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Errorf("line %d after the torn one: %v", i+3, err)
		}
	}
}

func TestHostSessionGoneWhileStdinBlocked(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("STUB-DEAF"))
	r, writing := startHostObservingWrites(t, c, func(cfg *Config) { cfg.StopGrace = 300 * time.Millisecond })
	f.waitEvent(isState("running"))
	one := f.push("message", stream.UserMessage("one"))
	for !slices.Contains(f.ackedIDs(), one) {
		time.Sleep(10 * time.Millisecond)
	}
	f.push("message", stream.UserMessage(strings.Repeat("y", 4<<20)))
	waitWrite(t, writing)
	f.setGone()
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestHostKillsLeftoverProcessGroup(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("STUB-BG start a server"))
	r := startHost(t, c, nil)
	i, evs := f.waitEvent(func(e model.AgentEvent) bool {
		return e.Source == "claude" && strings.Contains(string(e.Payload), "Background pid ")
	})
	var pid int
	if _, err := fmt.Sscanf(string(evs[i].Payload)[strings.Index(string(evs[i].Payload), "Background pid "):], "Background pid %d", &pid); err != nil || pid <= 0 {
		t.Fatalf("no pid in %s: %v", evs[i].Payload, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	f.waitEvent(isState("idle"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	// The orphan is reaped by launchd once killed, which may take a moment.
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("background process %d outlived claude", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// --- images ---

const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// shellClaude replaces claude with a shell script: it prints the fixture and
// then copies everything it reads on stdin into a file, so a test sees exactly
// what the host wrote to claude.
func shellClaude(t *testing.T, fixture string) (mod func(*Config), out string) {
	t.Helper()
	dir := t.TempDir()
	out = dir + "/stdin.txt"
	fix := dir + "/fixture.jsonl"
	if err := os.WriteFile(fix, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(cfg *Config) {
		cfg.ClaudeArgv = []string{"sh", "-c", `cat "$FIX"; exec cat > "$OUT"`, "sh"}
		cfg.Env = append(os.Environ(), "FIX="+fix, "OUT="+out)
	}, out
}

func refLine(ids ...string) []byte {
	refs := make([]stream.ImageRef, len(ids))
	for i, id := range ids {
		refs[i] = stream.ImageRef{ID: id, MediaType: "image/png"}
	}
	return stream.UserMessageWithImages("look", refs)
}

func TestMessageWithRefsIsInlinedForClaude(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	raw, _ := base64.StdEncoding.DecodeString(pngB64)
	f.images["a.png"] = raw
	mod, out := shellClaude(t, "")
	r := startHost(t, c, mod)
	line := refLine("a.png")
	id := f.push("message", line)
	f.waitEvent(isType("owner", "user"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"data":"`+pngB64+`"`) || strings.Contains(string(got), "milepost_ref") {
		t.Errorf("claude read %s", got)
	}
	var owner model.AgentEvent
	for _, e := range f.sorted() {
		if e.Source == "owner" {
			owner = e
		}
	}
	if string(owner.Payload) != string(line) {
		t.Errorf("owner event = %s, want the reference line %s", owner.Payload, line)
	}
	if !slices.Contains(f.ackedIDs(), id) {
		t.Errorf("command %s not acked: %v", id, f.ackedIDs())
	}
}

func TestRepeatedAnswerReachesClaudeOnce(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	mod, out := shellClaude(t, "")
	r := startHost(t, c, mod)
	// The server gave up waiting for the first ack and the owner answered
	// again. Both commands reach the host, but claude must get one response.
	line := stream.ControlResponse("req-1", stream.Answer{Behavior: "allow"})
	first := f.push("answer", line)
	second := f.push("answer", line)
	other := f.push("answer", stream.ControlResponse("req-2", stream.Answer{Behavior: "allow"}))
	deadline := time.Now().Add(20 * time.Second)
	for _, id := range []string{first, second, other} {
		for !slices.Contains(f.ackedIDs(), id) {
			if time.Now().After(deadline) {
				t.Fatalf("command %s was not acked: %v", id, f.ackedIDs())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(got), `"request_id":"req-1"`); n != 1 {
		t.Errorf("claude read req-1 %d times, want 1: %s", n, got)
	}
	if n := strings.Count(string(got), `"request_id":"req-2"`); n != 1 {
		t.Errorf("claude read req-2 %d times, want 1: %s", n, got)
	}
	owners := 0
	for _, e := range f.sorted() {
		if e.Source == "owner" {
			owners++
		}
	}
	if owners != 2 {
		t.Errorf("%d owner events, want 2", owners)
	}
}

func TestMessageWithMissingImageIsNotWritten(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	mod, out := shellClaude(t, "")
	r := startHost(t, c, mod)
	bad := f.push("message", refLine("gone.png"))
	_, evs := f.waitEvent(isType("host", "host/warning"))
	// The loop is not wedged: a later plain message goes through and is acked.
	ok := f.push("message", stream.UserMessage("after"))
	f.waitEvent(isType("owner", "user"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	var warn string
	for _, e := range evs {
		if e.Type == "host/warning" {
			warn = string(e.Payload)
		}
	}
	if !strings.Contains(warn, "gone.png") {
		t.Errorf("warning = %s, want it to name the image", warn)
	}
	got, _ := os.ReadFile(out)
	if strings.Contains(string(got), "gone.png") || strings.Contains(string(got), "look") || !strings.Contains(string(got), "after") {
		t.Errorf("claude read %s", got)
	}
	for _, e := range f.sorted() {
		if e.Source == "owner" && strings.Contains(string(e.Payload), "gone.png") {
			t.Errorf("an owner event was recorded for the unsent message: %s", e.Payload)
		}
	}
	acked := f.ackedIDs()
	if slices.Contains(acked, bad) || !slices.Contains(acked, ok) {
		t.Errorf("acked = %v, want %s only", acked, ok)
	}
	// The owner is told why, instead of waiting for "not reachable".
	if reason := f.failedReason(bad); !strings.Contains(reason, "gone.png") {
		t.Errorf("failure reason = %q, want it to name the image", reason)
	}
}

// Uploading an image claude printed must not stop the host from reading
// claude's output. The fixture prints an image and then more than a pipe holds;
// its `cat` finishes, and so claude starts reading its stdin, only if the host
// keeps reading while the upload is stuck.
func TestSlowImageUploadDoesNotBlockOutput(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	release := make(chan struct{})
	f.uploadGate = release
	var fixture strings.Builder
	fixture.WriteString(assistantImageLine(pngB64))
	filler := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` +
		strings.Repeat("x", 100) + `"}]},"session_id":"s","uuid":"u"}` + "\n"
	for range 3000 {
		fixture.WriteString(filler)
	}
	mod, out := shellClaude(t, fixture.String())
	r := startHost(t, c, mod)
	f.push("message", stream.UserMessage("after"))
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := os.ReadFile(out)
		if strings.Contains(string(got), "after") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the host stopped reading claude's output while an image upload was stuck")
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	// Order is kept: the image event comes first, with its reference.
	for _, e := range f.sorted() {
		if e.Source == "claude" {
			if !strings.Contains(string(e.Payload), `"milepost_ref"`) {
				t.Errorf("first claude event = %.200s, want the image line", e.Payload)
			}
			break
		}
	}
}

func assistantImageLine(b64 string) string {
	return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"shot"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + b64 + `"}}]},"session_id":"s","uuid":"u"}` + "\n"
}

func TestClaudeImageBlockBecomesRefBeforeTruncate(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	big := make([]byte, 150<<10) // 200 KB of base64, over Truncate's 64 KiB
	for i := range big {
		big[i] = byte(i)
	}
	mod, _ := shellClaude(t, assistantImageLine(base64.StdEncoding.EncodeToString(big)))
	r := startHost(t, c, mod)
	f.waitEvent(isType("claude", "assistant"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	var p []byte
	for _, e := range f.sorted() {
		if e.Source == "claude" {
			p = e.Payload
		}
	}
	if !json.Valid(p) || !strings.Contains(string(p), `"milepost_ref"`) || !strings.Contains(string(p), `"id":"up1.png"`) || len(p) > 1<<10 {
		t.Errorf("payload (%d bytes) = %.300s", len(p), p)
	}
	if !bytes.Equal(f.images["up1.png"], big) {
		t.Error("the uploaded image differs from claude's")
	}
}

// The echo of an owner message (--replay-user-messages) is claude-sourced too.
// The real echo shape for a message with images was not recorded, so this line
// is hand made and unverified: the behavior relied on is only that any base64
// image block under message.content becomes a reference.
func TestEchoedUserImageBecomesRef(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	fixture := `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"hi"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngB64 + `"}}]},` +
		`"session_id":"s","uuid":"u","isReplay":true}` + "\n"
	mod, _ := shellClaude(t, fixture)
	r := startHost(t, c, mod)
	f.waitEvent(isType("claude", "user"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.sorted() {
		if e.Source == "claude" {
			if strings.Contains(string(e.Payload), pngB64) || !strings.Contains(string(e.Payload), `"milepost_ref"`) {
				t.Errorf("echo = %s", e.Payload)
			}
		}
	}
}

func TestExtractFailureDropsImage(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	f.failImages = true
	mod, _ := shellClaude(t, assistantImageLine(pngB64))
	r := startHost(t, c, mod)
	f.waitEvent(isType("claude", "assistant"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.sorted() {
		if e.Source == "claude" {
			if !json.Valid(e.Payload) || strings.Contains(string(e.Payload), pngB64) ||
				!strings.Contains(string(e.Payload), "[image dropped]") || !strings.Contains(string(e.Payload), `"shot"`) {
				t.Errorf("event = %s", e.Payload)
			}
		}
	}
}

// The exit event of a Codex session names codex, not claude.
func TestHostCodexExitNamesCodex(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	info := newInfo("hello")
	info.Backend = model.AgentBackendCodex
	f, c := newFakeServer(t, info)
	r := startHost(t, c, func(cfg *Config) { cfg.CodexArgv = []string{script} })
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	_, evs := f.waitEvent(isType("host", "host/exit"))
	var p struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(evs[len(evs)-1].Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Reason != "codex_exited" || p.Message != "codex exited with code 3" {
		t.Errorf("host/exit = %+v", p)
	}
}

// Codex resumes through the bridge, not argv, so host/start carries the flag
// that the timeline reads to say "Agent resumed".
func TestHostStartRecordsResume(t *testing.T) {
	t.Parallel()
	for _, resume := range []bool{false, true} {
		script := filepath.Join(t.TempDir(), "codex")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		info := newInfo("")
		info.Backend = model.AgentBackendCodex
		info.Resume = resume
		f, c := newFakeServer(t, info)
		r := startHost(t, c, func(cfg *Config) { cfg.CodexArgv = []string{script} })
		if err := r.wait(t, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		f.waitEvent(isType("host", "host/exit"))
		for _, e := range f.sorted() {
			if e.Type != "host/start" {
				continue
			}
			var p struct {
				Resume bool `json:"resume"`
			}
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.Resume != resume {
				t.Errorf("resume=%v: host/start payload = %s", resume, e.Payload)
			}
		}
	}
}

// A Codex process gets pnpm's store pinned and writable, and the network.
func TestHostCodexGetsPnpmStoreAndNetwork(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	script := filepath.Join(dir, "codex")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" \"store=$pnpm_config_store_dir\" > " + out + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	info := newInfo("hello")
	info.Backend = model.AgentBackendCodex
	_, c := newFakeServer(t, info)
	r := startHost(t, c, func(cfg *Config) {
		cfg.CodexArgv = []string{script}
		cfg.Env = []string{"HOME=/h", "PNPM_HOME=/h/pnpm", "GOCACHE=/h/gocache", "GOMODCACHE=/h/gomod"}
	})
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{
		"-c", `sandbox_workspace_write.writable_roots=["/h/pnpm/store","/h/gocache","/h/gomod"]`,
		"-c", "sandbox_workspace_write.network_access=true", "app-server",
		"store=/h/pnpm/store",
	}
	if !slices.Equal(got, want) {
		t.Errorf("codex got %q, want %q", got, want)
	}
}

func TestRestoreFilesStopsWithTheHost(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// exec, so the kill reaches sleep itself and closes the output pipe.
	script := filepath.Join(dir, "claude")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &host{cfg: Config{SessionID: "S1"}, kick: make(chan struct{}, 1)}
	stop, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.restoreFiles(stop, []string{script}, &client.AgentHostInfo{ConversationID: "c1", Worktree: dir}, "p1", os.Environ())
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("restoreFiles did not return after the stop request")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pending) != 1 || h.pending[0].Type != "host/warning" ||
		!strings.Contains(string(h.pending[0].Payload), "interrupted") {
		t.Errorf("events = %+v, want one interruption warning", h.pending)
	}
}

func TestHostCodexTaskCannotRestartItself(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	script := filepath.Join(dir, "codex")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + out + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	info := newInfo("hello")
	info.Backend = model.AgentBackendCodex
	info.InjectPlugin = true
	_, c := newFakeServer(t, info)
	r := startHost(t, c, func(cfg *Config) {
		cfg.CodexArgv = []string{script}
		cfg.SpoolDir = filepath.Join(dir, "spool")
	})
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var enabled string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "mcp_servers.milepost.enabled_tools=") {
			enabled = l
		}
	}
	if enabled == "" || strings.Contains(enabled, "restart_agent_session") || !strings.Contains(enabled, `"update_task"`) {
		t.Errorf("enabled_tools = %q", enabled)
	}
}

func TestClaudeArgsAddDirs(t *testing.T) {
	t.Parallel()
	got := strings.Join(ClaudeArgs(client.AgentHostInfo{ConversationID: "u1", AddDirs: []string{"/a", "/b"}}, ""), "\x00")
	if !strings.Contains(got, "--add-dir\x00/a\x00--add-dir\x00/b") {
		t.Errorf("args lack the --add-dir pairs: %q", got)
	}
	if got := ClaudeArgs(client.AgentHostInfo{ConversationID: "u1"}, ""); slices.Contains(got, "--add-dir") {
		t.Errorf("args = %q, want no --add-dir", got)
	}
}
