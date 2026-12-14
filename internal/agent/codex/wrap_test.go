package codex

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeServer is an in-process app-server: it records what milepost sends and the
// test scripts its answers.
type fakeServer struct {
	t     *testing.T
	toSrv *io.PipeReader // what milepost wrote
	fromW *io.PipeWriter // what the server prints
	lines chan map[string]any
	// reads holds the account/rateLimits/read requests. The server answers
	// them with no usage, so tests of the conversation need not expect them.
	reads chan map[string]any
}

func newFake(t *testing.T) (*fakeServer, io.WriteCloser, io.Reader) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	f := &fakeServer{t: t, toSrv: inR, fromW: outW, lines: make(chan map[string]any, 100), reads: make(chan map[string]any, 100)}
	go func() {
		sc := bufio.NewScanner(inR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Errorf("milepost wrote bad json: %s", sc.Bytes())
				continue
			}
			if m["method"] == "account/rateLimits/read" {
				f.reads <- m
				go func() { _, _ = io.WriteString(outW, `{"id":`+idOf(m)+`,"result":{"rateLimits":{}}}`+"\n") }()
				continue
			}
			f.lines <- m
		}
		close(f.lines)
		_ = outW.Close() // the server exits on stdin EOF
	}()
	return f, inW, outR
}

// next waits for the next line milepost sent.
func (f *fakeServer) next() map[string]any {
	f.t.Helper()
	select {
	case m, ok := <-f.lines:
		if !ok {
			f.t.Fatal("milepost closed the server's stdin")
		}
		return m
	case <-time.After(5 * time.Second):
		f.t.Fatal("timed out waiting for a line from milepost")
	}
	return nil
}

func (f *fakeServer) say(s string) {
	f.t.Helper()
	if _, err := io.WriteString(f.fromW, s+"\n"); err != nil {
		f.t.Fatal(err)
	}
}

// handshake answers initialize and thread/start or thread/resume.
func (f *fakeServer) handshake(threadID string) (threadReq map[string]any) {
	f.t.Helper()
	init := f.next()
	if init["method"] != "initialize" {
		f.t.Fatalf("first line: %v", init)
	}
	f.say(`{"id":` + idOf(init) + `,"result":{"userAgent":"fake"}}`)
	if n := f.next(); n["method"] != "initialized" || n["id"] != nil {
		f.t.Fatalf("second line: %v", n)
	}
	th := f.next()
	if m := th["method"]; m != "thread/start" && m != "thread/resume" {
		f.t.Fatalf("third line: %v", th)
	}
	f.say(`{"id":` + idOf(th) + `,"result":{"thread":{"id":"` + threadID + `"},"model":"gpt-fake","cwd":"/w"}}`)
	return th
}

func idOf(m map[string]any) string {
	b, _ := json.Marshal(m["id"])
	return string(b)
}

// hostReader reads Claude-shaped lines from out.
type hostReader struct {
	t  *testing.T
	ch chan map[string]any
}

func newHostReader(t *testing.T, out io.Reader) *hostReader {
	h := &hostReader{t: t, ch: make(chan map[string]any, 100)}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Errorf("bad line from out: %s", sc.Bytes())
				continue
			}
			h.ch <- m
		}
		close(h.ch)
	}()
	return h
}

func (h *hostReader) next() map[string]any {
	h.t.Helper()
	select {
	case m, ok := <-h.ch:
		if !ok {
			h.t.Fatal("out ended")
		}
		return m
	case <-time.After(5 * time.Second):
		h.t.Fatal("timed out waiting for a line on out")
	}
	return nil
}

func (h *hostReader) nextOfType(typ string) map[string]any {
	h.t.Helper()
	for {
		if m := h.next(); m["type"] == typ {
			return m
		}
	}
}

func TestWrapRoundTrip(t *testing.T) {
	f, srvIn, srvOut := newFake(t)
	in, out := Wrap(srvIn, srvOut, Options{Cwd: "/w", Model: "gpt-fake", Effort: "low"})
	h := newHostReader(t, out)

	// Written before the thread exists: it must queue, and the write must not block.
	if _, err := io.WriteString(in, `{"type":"user","message":{"role":"user","content":"hello"}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	th := f.handshake("th-1")
	if th["method"] != "thread/start" || th["params"].(map[string]any)["model"] != "gpt-fake" {
		t.Fatalf("thread/start: %v", th)
	}
	if init := h.nextOfType("system"); init["subtype"] != "init" || init["session_id"] != "th-1" {
		t.Fatalf("init: %v", init)
	}
	turn := f.next()
	p := turn["params"].(map[string]any)
	if turn["method"] != "turn/start" || p["threadId"] != "th-1" || p["effort"] != "low" {
		t.Fatalf("turn/start: %v", turn)
	}
	if u := h.nextOfType("user"); u["isReplay"] != true {
		t.Fatalf("replay: %v", u)
	}
	f.say(`{"id":` + idOf(turn) + `,"result":{"turn":{"id":"tu-1","status":"inProgress","items":[]}}}`)
	f.say(`{"method":"item/started","params":{"threadId":"th-1","turnId":"tu-1","startedAtMs":1,"item":{"id":"m1","type":"agentMessage","text":""}}}`)
	f.say(`{"method":"item/agentMessage/delta","params":{"delta":"he"}}`)
	f.say(`{"method":"item/completed","params":{"threadId":"th-1","turnId":"tu-1","completedAtMs":2,"item":{"id":"m1","type":"agentMessage","text":"hi there"}}}`)
	f.say(`{"method":"turn/completed","params":{"threadId":"th-1","turn":{"id":"tu-1","status":"completed","items":[]}}}`)
	if a := h.nextOfType("assistant"); a["message"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"] != "hi there" {
		t.Fatalf("assistant: %v", a)
	}
	if r := h.nextOfType("result"); r["subtype"] != "success" || r["result"] != "hi there" || r["is_error"] != false {
		t.Fatalf("result: %v", r)
	}

	// Server EOF ends out after Close.
	_ = in.Close()
	for {
		select {
		case _, ok := <-h.ch:
			if !ok {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("out did not end after Close")
		}
	}
}

func TestWrapApprovalAllowAndDeny(t *testing.T) {
	for _, tc := range []struct{ behavior, decision string }{{"allow", "accept"}, {"deny", "decline"}} {
		t.Run(tc.behavior, func(t *testing.T) {
			f, srvIn, srvOut := newFake(t)
			in, out := Wrap(srvIn, srvOut, Options{})
			defer func() { _ = in.Close() }()
			h := newHostReader(t, out)
			f.handshake("th")
			write(t, in, `{"type":"user","message":{"role":"user","content":"rm it"}}`+"\n")
			turn := f.next()
			f.say(`{"id":` + idOf(turn) + `,"result":{"turn":{"id":"tu","status":"inProgress","items":[]}}}`)
			f.say(`{"id":40,"method":"item/commandExecution/requestApproval","params":{"threadId":"th","turnId":"tu","itemId":"c1","startedAtMs":1,"command":"rm x","cwd":"/w"}}`)
			req := h.nextOfType("control_request")
			r := req["request"].(map[string]any)
			if r["subtype"] != "can_use_tool" || r["tool_name"] != "Bash" {
				t.Fatalf("%v", req)
			}
			write(t, in, `{"type":"control_response","response":{"subtype":"success","request_id":"`+req["request_id"].(string)+`","response":{"behavior":"`+tc.behavior+`"}}}`+"\n")
			resp := f.next()
			if resp["id"] != float64(40) || resp["result"].(map[string]any)["decision"] != tc.decision {
				t.Fatalf("response: %v", resp)
			}
		})
	}
}

func TestWrapInterrupt(t *testing.T) {
	f, srvIn, srvOut := newFake(t)
	in, out := Wrap(srvIn, srvOut, Options{})
	defer func() { _ = in.Close() }()
	h := newHostReader(t, out)
	f.handshake("th")
	write(t, in, `{"type":"user","message":{"role":"user","content":"long"}}`+"\n")
	turn := f.next()
	f.say(`{"id":` + idOf(turn) + `,"result":{"turn":{"id":"tu","status":"inProgress","items":[]}}}`)
	write(t, in, `{"type":"control_request","request_id":"r1","request":{"subtype":"interrupt"}}`+"\n")
	it := f.next()
	p, _ := it["params"].(map[string]any)
	if it["method"] != "turn/interrupt" || p["threadId"] != "th" || p["turnId"] != "tu" {
		t.Fatalf("interrupt: %v", it)
	}
	f.say(`{"id":` + idOf(it) + `,"result":{}}`)
	f.say(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"interrupted","items":[]}}}`)
	if r := h.nextOfType("result"); r["is_error"] != true || r["subtype"] != "error_during_execution" {
		t.Fatalf("result: %v", r)
	}
}

func TestWrapResume(t *testing.T) {
	f, srvIn, srvOut := newFake(t)
	in, out := Wrap(srvIn, srvOut, Options{Resume: true, ThreadID: "old-thread", Mode: "read-only"})
	defer func() { _ = in.Close() }()
	h := newHostReader(t, out)
	th := f.handshake("old-thread")
	p := th["params"].(map[string]any)
	if th["method"] != "thread/resume" || p["threadId"] != "old-thread" || p["sandbox"] != "read-only" {
		t.Fatalf("resume: %v", th)
	}
	if init := h.nextOfType("system"); init["session_id"] != "old-thread" {
		t.Fatalf("init: %v", init)
	}
	select {
	case m := <-f.lines:
		t.Fatalf("unexpected extra request (a new thread?): %v", m)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWrapReadOnlyChat(t *testing.T) {
	f, srvIn, srvOut := newFake(t)
	in, _ := Wrap(srvIn, srvOut, Options{ReadOnlyChat: true, Mode: "full-access", DeveloperInstructions: "answer only"})
	defer func() { _ = in.Close() }()
	p := f.handshake("th")["params"].(map[string]any)
	if p["sandbox"] != "read-only" || p["approvalPolicy"] != "never" || p["developerInstructions"] != "answer only" {
		t.Fatalf("settings: %v", p)
	}
}

func TestWrapServerExitEndsOut(t *testing.T) {
	srvOutR, srvOutW := io.Pipe()
	_, srvInW := io.Pipe()
	in, out := Wrap(srvInW, srvOutR, Options{})
	defer func() { _ = in.Close() }()
	_ = srvOutW.Close()
	done := make(chan error, 1)
	go func() { _, err := io.ReadAll(out); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("out did not end on server EOF")
	}
}

func TestWrapWriteDoesNotBlock(t *testing.T) {
	// Nobody reads out and the server never reads its stdin.
	_, srvInW := io.Pipe()
	srvOutR, _ := io.Pipe()
	in, _ := Wrap(srvInW, srvOutR, Options{})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			write(t, in, `{"type":"user","message":{"role":"user","content":"x"}}`+"\n")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Write blocked")
	}
}

// TestLiveCodexTurn runs the real codex once. It is off by default because it
// uses the owner's ChatGPT plan:
// MILEPOST_LIVE_CODEX=1 go test ./internal/agent/codex -run TestLiveCodexTurn -v
func TestLiveCodexTurn(t *testing.T) {
	if os.Getenv("MILEPOST_LIVE_CODEX") == "" {
		t.Skip("set MILEPOST_LIVE_CODEX=1 to run the real codex")
	}
	path, err := exec.LookPath("codex")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.Command(path, Args()...)
	cmd.Dir = t.TempDir()
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	in, out := Wrap(stdin, stdout, Options{Cwd: cmd.Dir, ReadOnlyChat: true, Logf: t.Logf})
	defer func() { _ = in.Close() }()
	h := newHostReader(t, out)
	write(t, in, `{"type":"user","message":{"role":"user","content":"Reply with the single word OK and nothing else."}}`+"\n")
	deadline := time.After(2 * time.Minute)
	for {
		select {
		case m, ok := <-h.ch:
			if !ok {
				t.Fatal("codex ended before a result")
			}
			t.Logf("%v", m)
			if m["type"] == "result" {
				if m["is_error"] == true || !strings.Contains(m["result"].(string), "OK") {
					t.Fatalf("result: %v", m)
				}
				return
			}
		case <-deadline:
			t.Fatal("no result in time")
		}
	}
}

func write(t *testing.T, w io.Writer, s string) {
	t.Helper()
	if _, err := io.WriteString(w, s); err != nil {
		t.Fatal(err)
	}
}

func TestWriteAfterServerExitFails(t *testing.T) {
	f, srvIn, srvOut := newFake(t)
	in, out := Wrap(srvIn, srvOut, Options{})
	h := newHostReader(t, out)
	f.handshake("th-1")
	h.nextOfType("system")
	// The server exits: its output ends.
	_ = f.fromW.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := io.WriteString(in, `{"type":"user","message":{"role":"user","content":"late"}}`+"\n")
		if err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a write after the app-server exited still succeeded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
