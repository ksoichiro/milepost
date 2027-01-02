package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
	"github.com/ksoichiro/milepost/internal/usageprobe"
)

type agentAPIEnv struct {
	st      *store.Store
	url     string
	handler http.Handler
}

// newAgentAPI starts a server over a store with project MOD (repo path set)
// and task MOD-1.
func newAgentAPI(t *testing.T, mod func(*server.Options)) *agentAPIEnv {
	t.Helper()
	return newAgentAPIQueue(t, mod, nil)
}

// newAgentAPIQueue is newAgentAPI with a command queue the test can read, to
// play the host.
func newAgentAPIQueue(t *testing.T, mod func(*server.Options), q *agent.Queue) *agentAPIEnv {
	t.Helper()
	return newAgentAPIQueueGrace(t, mod, q, 200*time.Millisecond)
}

// hostPlayedGrace is the StopGrace for tests that play the host with
// playHost. Its stop answer takes a queue poll and an HTTP round trip, which
// under -race and parallel load can exceed the short default and made the
// stop look unanswered (a 409 or 503 where 204 was expected).
const hostPlayedGrace = 10 * time.Second

// newAgentAPIQueueGrace is newAgentAPIQueue with the given StopGrace.
func newAgentAPIQueueGrace(t *testing.T, mod func(*server.Options), q *agent.Queue, grace time.Duration) *agentAPIEnv {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// Without a queue no host answers a stop, so finishing a live session gives
	// up on it after StopGrace; callers keep it short for those tests.
	o := server.Options{Version: "test", Token: agentToken,
		Agent: agent.NewManager(st, agent.ManagerConfig{Queue: q, StopGrace: grace, Images: images.New(t.TempDir()), PendingImages: images.NewPendingStore(t.TempDir()),
			Spawn: func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }})}
	if mod != nil {
		mod(&o)
	}
	h := server.New(st, o)
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	ctx := t.Context()
	repo := t.TempDir()
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	return &agentAPIEnv{st: st, url: ts.URL, handler: h}
}

func (e *agentAPIEnv) do(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var r bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&r).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, e.url+path, &r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAgentStatusNeedsToken(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", "", nil)
	if status != http.StatusOK || out["available"] != false || out["reason"] != "Agent sessions require a server token" ||
		out["finish_available"] != false {
		t.Errorf("status = %d %v", status, out)
	}

	e = newAgentAPI(t, nil)
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", agentToken, nil)
	if status != http.StatusOK || out["available"] != true || out["reason"] != "" || out["finish_available"] != true {
		t.Errorf("with token: status = %d %v", status, out)
	}

	// Finishing does not run claude, so it stays available without it.
	e = newAgentAPI(t, func(o *server.Options) { o.AgentReason = "git not found" })
	_, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", agentToken, nil)
	if out["available"] != false || out["reason"] != "git not found" || out["finish_available"] != true {
		t.Errorf("git missing: %v", out)
	}
	status, _ = e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", agentToken, map[string]any{"prompt": "x"})
	if status != http.StatusServiceUnavailable {
		t.Errorf("start with git missing = %d", status)
	}
}

func TestAgentStatusStubWithoutToken(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, func(o *server.Options) { o.Token = ""; o.AgentStub = true })
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", "", nil)
	if status != http.StatusOK || out["available"] != true || out["reason"] != "" {
		t.Errorf("status = %d %v", status, out)
	}
}

func TestStartRejectsBadMode(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", agentToken,
		map[string]any{"prompt": "x", "permission_mode": "yolo"})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("bad mode = %d", status)
	}
	status, _ = e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", agentToken, map[string]any{"prompt": "  "})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("blank prompt = %d", status)
	}
	// Without a token (and not in stub mode) the endpoint is off.
	e = newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	status, _ = e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", "", map[string]any{"prompt": "x"})
	if status != http.StatusForbidden {
		t.Errorf("no token = %d", status)
	}
}

func TestStartConflictWhileLive(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ConversationID: "33333333-3333-4333-8333-333333333333", WorktreePath: "/tmp/wt", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", agentToken, map[string]any{"prompt": "again"})
	if status != http.StatusConflict {
		t.Errorf("start while live = %d", status)
	}
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID, agentToken, nil)
	if status != http.StatusOK || out["id"] != a.ID {
		t.Errorf("get session = %d %v", status, out)
	}
	status, _ = e.do(t, http.MethodGet, "/api/v1/agent-sessions/nope", agentToken, nil)
	if status != http.StatusNotFound {
		t.Errorf("get unknown session = %d", status)
	}
}

// liveSession creates a running session on MOD-1 whose host was just heard of.
func (e *agentAPIEnv) liveSession(t *testing.T) *model.AgentSession {
	t.Helper()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ConversationID: "44444444-4444-4444-8444-444444444444", WorktreePath: "/tmp/wt", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	state, now := model.AgentRunning, time.Now()
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &now}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAgentEventsList(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	evs := []model.AgentEvent{
		{Seq: 1, Source: "claude", Type: "system/init", Payload: json.RawMessage(`{"type":"system"}`)},
		{Seq: 2, Source: "claude", Type: "assistant", Payload: json.RawMessage(`{"type":"assistant"}`)},
	}
	if _, err := e.st.AppendAgentEvents(t.Context(), a.ID, evs); err != nil {
		t.Fatal(err)
	}
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID+"/events?after=1&limit=10", agentToken, nil)
	list, _ := out["events"].([]any)
	if status != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["seq"] != float64(2) {
		t.Errorf("events = %d %v", status, out)
	}
	if status, _ = e.do(t, http.MethodGet, "/api/v1/agent-sessions/nope/events", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("unknown session = %d", status)
	}
}

func TestAgentEventsListLatest(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	var evs []model.AgentEvent
	for i := int64(1); i <= 5; i++ {
		evs = append(evs, model.AgentEvent{Seq: i, Source: "claude", Type: "assistant", Payload: json.RawMessage(`{"type":"assistant"}`)})
	}
	if _, err := e.st.AppendAgentEvents(t.Context(), a.ID, evs); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string][]float64{
		"latest=true&limit=2":          {4, 5},
		"latest=true&before=4&limit=2": {2, 3},
		"after=1&limit=10":             {2, 3, 4, 5},
	} {
		status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID+"/events?"+query, agentToken, nil)
		list, _ := out["events"].([]any)
		got := []float64{}
		for _, ev := range list {
			got = append(got, ev.(map[string]any)["seq"].(float64))
		}
		if status != http.StatusOK || !slices.Equal(got, want) {
			t.Errorf("%s: %d %v, want %v", query, status, got, want)
		}
	}
}

func TestAgentCommandsOnSessionWithoutHost(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	stopped, old := model.AgentStopped, time.Now().Add(-5*time.Minute)
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped, HostSeenAt: &old}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/agent-sessions/" + a.ID
	if status, _ := e.do(t, http.MethodPost, base+"/interrupt", agentToken, nil); status != http.StatusServiceUnavailable {
		t.Errorf("interrupt = %d, want 503", status)
	}
	status, _ := e.do(t, http.MethodPost, base+"/answers", agentToken, map[string]any{"request_id": "r", "behavior": "allow"})
	if status != http.StatusConflict {
		t.Errorf("answer = %d, want 409", status)
	}
	if status, _ := e.do(t, http.MethodPost, base+"/messages", agentToken, map[string]any{"text": "  "}); status != http.StatusUnprocessableEntity {
		t.Errorf("blank message = %d", status)
	}
	if status, _ := e.do(t, http.MethodPost, base+"/shell", agentToken, map[string]any{"command": ""}); status != http.StatusUnprocessableEntity {
		t.Errorf("blank shell command = %d, want 422", status)
	}
}

func TestStreamSendsNewEvents(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.url+"/api/v1/agent-sessions/"+a.ID+"/stream?after=0", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || ct != "text/event-stream" {
		t.Fatalf("status = %d, content type %q", resp.StatusCode, ct)
	}
	frames := make(chan [2]string, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 1<<20)
		var event string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				frames <- [2]string{event, strings.TrimPrefix(line, "data: ")}
			}
		}
		close(frames)
	}()
	// The catch-up frame carries the session even with no events yet.
	if f := <-frames; f[0] != "session" {
		t.Fatalf("first frame = %v", f)
	}
	status, _ := e.do(t, http.MethodPost, "/api/v1/agent-sessions/"+a.ID+"/events", agentToken, map[string]any{
		"events": []map[string]any{{"seq": 1, "source": "claude", "type": "assistant", "payload": map[string]any{"type": "assistant"}}}})
	if status != http.StatusOK {
		t.Fatalf("post events = %d", status)
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatal("stream ended")
			}
			if f[0] != "events" {
				continue
			}
			var evs []model.AgentEvent
			if err := json.Unmarshal([]byte(f[1]), &evs); err != nil {
				t.Fatal(err)
			}
			if len(evs) == 1 && evs[0].Seq == 1 {
				return
			}
		case <-timeout:
			t.Fatal("no events frame with seq 1")
		}
	}
}

// A live idle session gets a stop. The test plays no host, so the stop goes
// unanswered, the worktree is kept and the response names it.
func TestDeleteTaskStopsHostAndReportsKeptWorktree(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueue(t, nil, q)
	a := e.liveSession(t)
	idle := model.AgentIdle
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &idle}); err != nil {
		t.Fatal(err)
	}
	status, out := e.do(t, http.MethodDelete, "/api/v1/tasks/MOD-1", agentToken, nil)
	if kept, _ := out["kept_worktrees"].([]any); status != http.StatusOK || len(kept) != 1 || kept[0] != "/tmp/wt" {
		t.Fatalf("delete = %d %v", status, out)
	}
	cmds := q.Poll(t.Context(), a.ID, time.Second)
	if len(cmds) != 1 || cmds[0].Kind != "stop" {
		t.Errorf("commands = %+v, want one stop", cmds)
	}
}

// A turn in progress is not cut off by a delete.
func TestDeleteTaskWithTurnInProgressIs409(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueue(t, nil, q)
	e.liveSession(t) // running
	if status, _ := e.do(t, http.MethodDelete, "/api/v1/tasks/MOD-1", agentToken, nil); status != http.StatusConflict {
		t.Fatalf("delete = %d, want 409", status)
	}
	if status, _ := e.do(t, http.MethodGet, "/api/v1/tasks/MOD-1", agentToken, nil); status != http.StatusOK {
		t.Errorf("task after refused delete = %d", status)
	}
}

func TestStreamEndsWithBaseContext(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The real server sets BaseContext to the signal context.
	ts := httptest.NewUnstartedServer(e.handler)
	ts.Config.BaseContext = func(net.Listener) context.Context { return base }
	ts.Start()
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/agent-sessions/"+a.ID+"/stream", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	done := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, resp.Body); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream outlived the base context")
	}
}

func TestFinishEndpoints(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)

	if status, _ := e.do(t, http.MethodGet, "/api/v1/tasks/MOD-1/finish-candidates", "", nil); status != http.StatusUnauthorized {
		t.Errorf("candidates without token = %d", status)
	}
	status, out := e.do(t, http.MethodGet, "/api/v1/tasks/MOD-1/finish-candidates", agentToken, nil)
	if c, ok := out["candidates"].([]any); status != http.StatusOK || !ok || len(c) != 0 {
		t.Errorf("candidates = %d %v", status, out)
	}

	status, _ = e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{"https://github.com/o/r/pull/9"}})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("finish with an unlisted PR = %d", status)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.State == model.AgentFinished {
		t.Error("a rejected finish finished the session")
	}

	status, _ = e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}, "status": "Nope"})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("finish with an unknown status = %d", status)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.State == model.AgentFinished {
		t.Error("a rejected status finished the session")
	}

	status, out = e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}})
	if status != http.StatusAccepted {
		t.Fatalf("finish = %d %v", status, out)
	}
	if out["state"] != "running" || out["display_id"] != "MOD-1" || out["kind"] != "finish" {
		t.Errorf("job = %v", out)
	}
	waitJob(t, e, out["id"].(string), "succeeded")
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.State != model.AgentFinished {
		t.Errorf("state = %s", got.State)
	}

	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID+"/changes", agentToken, nil)
	if c, ok := out["changes"].([]any); status != http.StatusOK || !ok || len(c) != 0 {
		t.Errorf("changes = %d %v", status, out)
	}
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID+"/files", agentToken, nil)
	if f, ok := out["files"].([]any); status != http.StatusOK || !ok || len(f) != 0 {
		t.Errorf("files = %d %v", status, out)
	}
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID, agentToken, nil)
	if _, ok := out["preview_url"]; status != http.StatusOK || !ok {
		t.Errorf("session = %d %v", status, out)
	}
}

func TestAgentFileEndpoint(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	id, _ := model.ParseDisplayID("MOD-1")
	wt := t.TempDir()
	if err := os.WriteFile(filepath.Join(wt, "a.md"), []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ConversationID: "44444444-4444-4444-8444-444444444444", WorktreePath: wt, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/agent-sessions/" + a.ID + "/file"
	if status, _ := e.do(t, http.MethodGet, base+"?path=a.md", "", nil); status != http.StatusUnauthorized {
		t.Errorf("without token = %d", status)
	}
	status, out := e.do(t, http.MethodGet, base+"?path=a.md", agentToken, nil)
	if status != http.StatusOK || out["content"] != "# Hi\n" || out["kind"] != "text" {
		t.Errorf("file = %d %v", status, out)
	}
	for path, want := range map[string]int{
		"?path=..%2Fa.md": http.StatusUnprocessableEntity,
		"?path=nope.md":   http.StatusNotFound,
		"":                http.StatusUnprocessableEntity,
	} {
		if status, out := e.do(t, http.MethodGet, base+path, agentToken, nil); status != want {
			t.Errorf("%q = %d %v, want %d", path, status, out, want)
		}
	}
	gone := model.AgentFinished
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &gone}); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.do(t, http.MethodGet, base+"?path=a.md", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("finished session = %d", status)
	}
}

func TestAgentFileEndpointReadsADeletedFile(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	id, _ := model.ParseDisplayID("MOD-1")
	wt := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", wt, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	for name, content := range map[string]string{"gone.md": "# Old\n", "gone.bin": "a\x00b", "huge.txt": strings.Repeat("x\n", agent.MaxFileBytes)} {
		if err := os.WriteFile(filepath.Join(wt, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-q", "-m", "init")
	sha := git("rev-parse", "HEAD")
	git("rm", "-q", "gone.md", "gone.bin", "huge.txt")
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ConversationID: "44444444-4444-4444-8444-444444444444", WorktreePath: wt, Branch: "b", BaseCommit: sha, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/agent-sessions/" + a.ID + "/file?path="
	status, out := e.do(t, http.MethodGet, base+"gone.md", agentToken, nil)
	if diff, _ := out["diff"].(string); status != http.StatusOK || out["kind"] != "text" || out["change"] != "D" || !strings.Contains(diff, "-# Old") {
		t.Errorf("deleted = %d %v", status, out)
	}
	for name, kind := range map[string]string{"gone.bin": "binary", "huge.txt": "too_large"} {
		if status, out := e.do(t, http.MethodGet, base+name, agentToken, nil); status != http.StatusOK || out["kind"] != kind || out["change"] != "D" {
			t.Errorf("%s = %d %v", name, status, out)
		}
	}
	if status, _ := e.do(t, http.MethodGet, base+"never.md", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("a file that never was = %d", status)
	}
}

// waitJob polls the job until it reaches state.
func waitJob(t *testing.T, e *agentAPIEnv, id, state string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, out := e.do(t, http.MethodGet, "/api/v1/agent-jobs/"+id, agentToken, nil)
		if status == http.StatusOK && out["state"] == state {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s = %d %v, want %s", id, status, out, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFinishAccepted(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	e.liveSession(t)
	status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}})
	if status != http.StatusAccepted || out["state"] != "running" {
		t.Fatalf("finish = %d %v", status, out)
	}
	if _, ok := out["merge"].([]any); !ok {
		t.Errorf("merge = %v", out["merge"])
	}
	waitJob(t, e, out["id"].(string), "succeeded")
}

func TestFinishStillRejects(t *testing.T) {
	t.Parallel()
	// A long StopGrace keeps the first job waiting for the host until the test
	// stops the session, so the 409 below does not depend on how fast the second
	// request arrives under load.
	e := newAgentAPIQueueGrace(t, nil, nil, hostPlayedGrace)
	live := e.liveSession(t)
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}, "status": "Nope"}); status != http.StatusUnprocessableEntity {
		t.Errorf("unknown status = %d", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", "", map[string]any{"merge": []string{}}); status != http.StatusUnauthorized {
		t.Errorf("without token = %d", status)
	}
	// Nobody answers the stop, so the first job waits for the host until the
	// session is marked stopped below.
	status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}})
	if status != http.StatusAccepted {
		t.Fatalf("first finish = %d %v", status, out)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}}); status != http.StatusConflict {
		t.Errorf("concurrent finish = %d", status)
	}
	stopped := model.AgentStopped
	if err := e.st.UpdateAgentSession(t.Context(), live.ID, model.AgentSessionUpdate{State: &stopped}); err != nil {
		t.Fatal(err)
	}
	waitJob(t, e, out["id"].(string), "succeeded")
}

func TestFinishWithNothingToDoIsRejected(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	finished := model.AgentFinished
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &finished}); err != nil {
		t.Fatal(err)
	}
	if status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}}); status != http.StatusUnprocessableEntity {
		t.Errorf("only finished sessions = %d %v", status, out)
	}
	if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "no sessions"}); err != nil {
		t.Fatal(err)
	}
	if status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-2/finish", agentToken, map[string]any{"merge": []string{}}); status != http.StatusUnprocessableEntity {
		t.Errorf("no sessions = %d %v", status, out)
	}
	jobs, err := e.st.ListAgentJobs(t.Context(), model.AgentJobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Errorf("jobs = %+v, want none", jobs)
	}
}

func TestListAgentJobs(t *testing.T) {
	t.Parallel()
	// No token: the job endpoints are read-only and never gated.
	e := newAgentAPI(t, func(o *server.Options) { o.Token = ""; o.Agent = nil })
	ctx := t.Context()
	id := model.DisplayID{Prefix: "MOD", Number: 1}
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "y"}); err != nil {
		t.Fatal(err)
	}
	other := model.DisplayID{Prefix: "MOD", Number: 2}
	j1, err := e.st.CreateAgentJob(ctx, "tester", id, model.AgentJobFinish, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CompleteAgentJob(ctx, j1.ID, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	j2, err := e.st.CreateAgentJob(ctx, "tester", id, model.AgentJobFinish, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgentJob(ctx, "tester", other, model.AgentJobFinish, nil, ""); err != nil {
		t.Fatal(err)
	}

	ids := func(path string) []string {
		status, out := e.do(t, http.MethodGet, path, "", nil)
		if status != http.StatusOK {
			t.Fatalf("%s = %d %v", path, status, out)
		}
		items, _ := out["items"].([]any)
		var r []string
		for _, it := range items {
			r = append(r, it.(map[string]any)["id"].(string))
		}
		return r
	}
	if got := ids("/api/v1/agent-jobs?task=mod-1"); len(got) != 2 || got[0] != j2.ID || got[1] != j1.ID {
		t.Errorf("task filter = %v, want [%s %s]", got, j2.ID, j1.ID)
	}
	if got := ids("/api/v1/agent-jobs?task=MOD-1&state=succeeded"); len(got) != 1 || got[0] != j1.ID {
		t.Errorf("state filter = %v", got)
	}
	if got := ids("/api/v1/agent-jobs?limit=1"); len(got) != 1 {
		t.Errorf("limit = %v", got)
	}
	if got := ids("/api/v1/agent-jobs"); len(got) != 3 {
		t.Errorf("all = %v", got)
	}
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-jobs/"+j1.ID, "", nil)
	if status != http.StatusOK || out["id"] != j1.ID || out["state"] != "succeeded" {
		t.Errorf("get = %d %v", status, out)
	}
	if status, _ := e.do(t, http.MethodGet, "/api/v1/agent-jobs?task=MOD-99", "", nil); status != http.StatusNotFound {
		t.Errorf("unknown task = %d", status)
	}
}

func TestGetAgentJobNotFound(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	if status, _ := e.do(t, http.MethodGet, "/api/v1/agent-jobs/nope", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("status = %d", status)
	}
}

// fakeMergeGitHub reports every pull request as open and mergeable.
type fakeMergeGitHub struct{}

func (fakeMergeGitHub) View(_ context.Context, u string) (agent.PRStatus, error) {
	return agent.PRStatus{URL: u, Number: 7, State: "OPEN", Mergeable: true}, nil
}

func (fakeMergeGitHub) Merge(context.Context, string, string) error { return nil }

// A merge through Merge and finish leaves the pull request unwatched, so the
// server must check it once to record that it is merged.
func TestFinishChecksMergedPullRequests(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	repo := t.TempDir()
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	id := model.DisplayID{Prefix: "MOD", Number: 1}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	e := &agentAPIEnv{st: st}
	e.liveSession(t)
	const pr = "https://github.com/o/r/pull/7"
	if _, err := st.LinkPullRequest(ctx, "tester", id, model.LinkPullRequestInput{URL: pr, Branch: "b"}); err != nil {
		t.Fatal(err)
	}

	chk := &fakePRChecker{c: model.PRCheck{State: "MERGED", Checks: "passing", Mergeable: "UNKNOWN"}}
	w := prwatch.New(ctx, st, chk, time.Now)
	h := server.New(st, server.Options{Version: "test", Token: agentToken, PRWatch: w,
		Agent: agent.NewManager(st, agent.ManagerConfig{StopGrace: 200 * time.Millisecond, GitHub: fakeMergeGitHub{},
			Spawn: func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }})})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	e.url = ts.URL

	status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{pr}})
	if status != http.StatusAccepted {
		t.Fatalf("finish = %d %v", status, out)
	}
	chk.waitChecked(t)
	if got := chk.seen(); len(got) != 1 || got[0] != pr {
		t.Errorf("checked = %v, want [%s]", got, pr)
	}
}

func TestAgentAttentionList(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/attention", "", nil)
	if items, ok := out["items"].([]any); status != http.StatusOK || !ok || len(items) != 0 {
		t.Fatalf("empty attention = %d %v", status, out)
	}
	a := e.liveSession(t)
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/attention", "", nil)
	items, _ := out["items"].([]any)
	if status != http.StatusOK || len(items) != 1 {
		t.Fatalf("attention = %d %v", status, out)
	}
	got := items[0].(map[string]any)
	if got["session_id"] != a.ID || got["display_id"] != "MOD-1" || got["project_prefix"] != "MOD" ||
		got["badge"] != "working" || got["question"] != false {
		t.Errorf("item = %v", got)
	}
}

func TestAgentRateLimitEndpoint(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/rate-limit", agentToken, nil)
	if status != http.StatusOK {
		t.Fatalf("empty rate limit = %d %v", status, out)
	}
	for _, k := range []string{"received_at", "five_hour", "seven_day"} {
		if v, ok := out[k]; !ok || v != nil {
			t.Errorf("empty %s = %v (present %v), want null", k, v, ok)
		}
	}

	a := e.liveSession(t)
	const info = `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1793422800,"rateLimitType":"five_hour","unifiedWindows":{` +
		`"five_hour":{"utilization":0.08,"resetsAt":1793422800,"status":"allowed"},"seven_day":{"utilization":0.5,"resetsAt":1793426400,"status":"allowed"}}}}`
	var payload map[string]any
	if err := json.Unmarshal([]byte(info), &payload); err != nil {
		t.Fatal(err)
	}
	status, _ = e.do(t, http.MethodPost, "/api/v1/agent-sessions/"+a.ID+"/events", agentToken, map[string]any{
		"events": []map[string]any{{"seq": 1, "source": "claude", "type": "rate_limit_event", "payload": payload}}})
	if status != http.StatusOK {
		t.Fatalf("post events = %d", status)
	}
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/rate-limit", agentToken, nil)
	five, _ := out["five_hour"].(map[string]any)
	seven, _ := out["seven_day"].(map[string]any)
	if status != http.StatusOK || five == nil || seven == nil || five["utilization"] != 0.08 || seven["utilization"] != 0.5 {
		t.Fatalf("rate limit = %d %v", status, out)
	}
	if _, err := time.Parse(time.RFC3339, five["resets_at"].(string)); err != nil {
		t.Errorf("resets_at = %v: %v", five["resets_at"], err)
	}
}

func TestRefreshAgentRateLimit(t *testing.T) {
	t.Parallel()
	var calls []string
	var failWith error
	e := newAgentAPI(t, func(o *server.Options) {
		o.UsageProbe = func(_ context.Context, backend string) (json.RawMessage, error) {
			calls = append(calls, backend)
			if failWith != nil {
				return nil, failWith
			}
			return json.RawMessage(`{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.42,"resetsAt":1793422800,"status":"allowed"}}}`), nil
		}
	})
	const path = "/api/v1/agent-sessions/rate-limit/refresh"
	status, out := e.do(t, http.MethodPost, path+"?backend=codex", agentToken, nil)
	five, _ := out["five_hour"].(map[string]any)
	if status != http.StatusOK || five == nil || five["utilization"] != 0.42 || out["seven_day"] != nil || out["received_at"] == nil {
		t.Fatalf("refresh = %d %v", status, out)
	}
	if len(calls) != 1 || calls[0] != "codex" {
		t.Errorf("probe calls = %v", calls)
	}
	// The value is kept: a plain read of the same backend sees it, the other does not.
	_, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/rate-limit?backend=codex", agentToken, nil)
	if five, _ := out["five_hour"].(map[string]any); five == nil || five["utilization"] != 0.42 {
		t.Errorf("stored codex usage = %v", out)
	}
	_, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/rate-limit", agentToken, nil)
	if out["five_hour"] != nil {
		t.Errorf("claude usage leaked from codex: %v", out)
	}

	failWith = usageprobe.ErrUnavailable
	if status, _ := e.do(t, http.MethodPost, path, agentToken, nil); status != http.StatusServiceUnavailable {
		t.Errorf("missing cli = %d, want 503", status)
	}
	failWith = errors.New("not signed in")
	if status, out := e.do(t, http.MethodPost, path, agentToken, nil); status != http.StatusBadGateway || !strings.Contains(fmt.Sprint(out), "not signed in") {
		t.Errorf("probe failure = %d %v, want 502 with the reason", status, out)
	}
}

func TestRefreshAgentRateLimitNotConfigured(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	if status, _ := e.do(t, http.MethodPost, "/api/v1/agent-sessions/rate-limit/refresh", agentToken, nil); status != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", status)
	}
}

func TestCancelAgentAutoResume(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ConversationID: "44444444-4444-4444-8444-444444444444", WorktreePath: "/tmp/wt", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	reset := float64(time.Now().Add(time.Hour).Unix())
	if _, err := e.st.AppendAgentEvents(t.Context(), a.ID, []model.AgentEvent{{Seq: 1, Source: "claude", Type: "rate_limit_event",
		Payload: []byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":` + strconv.FormatFloat(reset, 'f', 0, 64) + `,"rateLimitType":"five_hour"}}`)}}); err != nil {
		t.Fatal(err)
	}
	_, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID, agentToken, nil)
	if out["resume_at"] == nil {
		t.Fatalf("resume_at not set: %v", out)
	}

	path := "/api/v1/agent-sessions/" + a.ID + "/auto-resume"
	if status, _ := e.do(t, http.MethodDelete, path, agentToken, nil); status != http.StatusNoContent {
		t.Fatalf("cancel = %d, want 204", status)
	}
	_, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID, agentToken, nil)
	if v, ok := out["resume_at"]; ok && v != nil {
		t.Errorf("resume_at after cancel = %v", v)
	}

	if status, _ := e.do(t, http.MethodDelete, "/api/v1/agent-sessions/nope/auto-resume", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", status)
	}
	if status, _ := e.do(t, http.MethodDelete, path, "", nil); status == http.StatusNoContent {
		t.Errorf("cancel without token = %d", status)
	}
}

// markedSession is liveSession with an attention mark set by milepost.
func (e *agentAPIEnv) markedSession(t *testing.T) *model.AgentSession {
	t.Helper()
	a := e.liveSession(t)
	// A host that was last heard of long ago makes the answer fail fast with
	// 409, instead of waiting for an agent that never takes it.
	stopped, old := model.AgentStopped, time.Now().Add(-5*time.Minute)
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped, HostSeenAt: &old}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetAgentAttention(t.Context(), a.ID, model.AttentionCIFailing, "c"); err != nil {
		t.Fatal(err)
	}
	return a
}

func (e *agentAPIEnv) attention(t *testing.T, id string) string {
	t.Helper()
	a, err := e.st.GetAgentSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a.Attention
}

func TestSendClearsAttentionOnlyFromAPI(t *testing.T) {
	t.Parallel()
	var mgr *agent.Manager
	e := newAgentAPI(t, func(o *server.Options) { mgr = o.Agent })
	a := e.markedSession(t)
	// Milepost's own reactions call Manager.Send directly. Whether the host takes
	// the message does not matter here, only that the mark stays.
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_ = mgr.Send(ctx, a.ID, "fix the build", nil)
	if got := e.attention(t, a.ID); got != model.AttentionCIFailing {
		t.Fatalf("attention after Manager.Send = %q", got)
	}
	// The owner's message clears it, even when the agent is slow to take it.
	e.do(t, http.MethodPost, "/api/v1/agent-sessions/"+a.ID+"/messages", agentToken, map[string]any{"text": "hello"})
	if got := e.attention(t, a.ID); got != "" {
		t.Errorf("attention after POST /messages = %q", got)
	}
}

func TestAnswerClearsAttention(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.markedSession(t)
	e.do(t, http.MethodPost, "/api/v1/agent-sessions/"+a.ID+"/answers", agentToken,
		map[string]any{"request_id": "r", "behavior": "allow"})
	if got := e.attention(t, a.ID); got != "" {
		t.Errorf("attention after POST /answers = %q", got)
	}
}

// playHost takes every command queued for the session and confirms it. A
// stop is answered with the host/exit event a real host sends, and each
// command kind is appended to *kinds when it is not nil.
func (e *agentAPIEnv) playHost(t *testing.T, q *agent.Queue, sid string, kinds *[]string, mu *sync.Mutex) {
	t.Helper()
	go func() {
		for t.Context().Err() == nil {
			for _, c := range q.Poll(t.Context(), sid, 50*time.Millisecond) {
				if mu != nil {
					mu.Lock()
					*kinds = append(*kinds, c.Kind)
					mu.Unlock()
				}
				q.Ack(sid, c.ID)
				if c.Kind == "stop" {
					e.do(t, http.MethodPost, "/api/v1/agent-sessions/"+sid+"/events", agentToken, map[string]any{
						"events": []map[string]any{{"seq": 1000, "source": "host", "type": "host/exit", "payload": map[string]any{}}}})
				}
			}
		}
	}()
}

// chatSession adds a chat of project MOD whose host was just heard of.
func (e *agentAPIEnv) chatSession(t *testing.T, prompt string) *model.AgentSession {
	t.Helper()
	a, err := e.st.CreateAgentChat(t.Context(), "owner", "MOD", model.NewAgentChat{
		ConversationID: "55555555-5555-4555-8555-" + strconv.FormatInt(time.Now().UnixNano()%1e12+1e11, 10), Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	state, now := model.AgentRunning, time.Now()
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &now}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestStartProjectChat(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/projects/MOD/chats"
	e := newAgentAPI(t, nil)
	// Without a token (and not in stub mode) the endpoint is off.
	off := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	if status, _ := off.do(t, http.MethodPost, path, "", map[string]any{"prompt": "x"}); status != http.StatusForbidden {
		t.Errorf("no token = %d, want 403", status)
	}
	if status, _ := e.do(t, http.MethodPost, path, agentToken, map[string]any{"prompt": "  "}); status != http.StatusUnprocessableEntity {
		t.Errorf("blank prompt = %d, want 422", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/projects/NOPE/chats", agentToken, map[string]any{"prompt": "x"}); status != http.StatusNotFound {
		t.Errorf("unknown prefix = %d, want 404", status)
	}
	if _, err := e.st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "NOR", Name: "No repo"}); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/projects/NOR/chats", agentToken, map[string]any{"prompt": "x"}); status != http.StatusUnprocessableEntity {
		t.Errorf("no repo_path = %d, want 422", status)
	}
}

func TestListProjectChats(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	first := e.chatSession(t, "first question")
	second := e.chatSession(t, "second question")
	// The list is ordered by activity, so a new event moves the first one up.
	if _, err := e.st.AppendAgentEvents(t.Context(), first.ID, []model.AgentEvent{
		{Seq: 1, Source: "claude", Type: "assistant", Payload: json.RawMessage(`{"type":"assistant"}`)}}); err != nil {
		t.Fatal(err)
	}
	// Reads need no token.
	off := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	if status, _ := off.do(t, http.MethodGet, "/api/v1/projects/MOD/chats", "", nil); status != http.StatusOK {
		t.Errorf("list without token = %d, want 200", status)
	}
	status, out := e.do(t, http.MethodGet, "/api/v1/projects/MOD/chats", agentToken, nil)
	items, _ := out["items"].([]any)
	if status != http.StatusOK || len(items) != 2 {
		t.Fatalf("list = %d %v", status, out)
	}
	var ids []string
	for _, it := range items {
		m := it.(map[string]any)
		ids = append(ids, m["id"].(string))
		for _, k := range []string{"title", "state", "badge", "created_at", "updated_at"} {
			if _, ok := m[k]; !ok {
				t.Errorf("item lacks %s: %v", k, m)
			}
		}
	}
	if ids[0] != first.ID || ids[1] != second.ID {
		t.Errorf("order = %v, want %s then %s", ids, first.ID, second.ID)
	}
	if status, _ := e.do(t, http.MethodGet, "/api/v1/projects/NOPE/chats", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("unknown prefix = %d, want 404", status)
	}
}

func TestListChatsSearch(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	first := e.chatSession(t, "first question")
	e.chatSession(t, "second question")
	if _, err := e.st.AppendAgentEvents(t.Context(), first.ID, []model.AgentEvent{
		{Seq: 1, Source: "claude", Type: "assistant",
			Payload: json.RawMessage(`{"message":{"content":[{"type":"text","text":"The Needle is here"}]}}`)}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/projects/MOD/chats", "/api/v1/help-chats"} {
		status, out := e.do(t, http.MethodGet, path+"?q=needle", agentToken, nil)
		items, _ := out["items"].([]any)
		if status != http.StatusOK {
			t.Fatalf("%s = %d", path, status)
		}
		if strings.HasPrefix(path, "/api/v1/projects") {
			if len(items) != 1 || items[0].(map[string]any)["id"] != first.ID {
				t.Errorf("%s items = %v", path, items)
			}
		} else if len(items) != 0 {
			t.Errorf("%s items = %v", path, items)
		}
	}
}

func TestRenameAgentChat(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	chat := e.chatSession(t, "old")
	task := e.liveSession(t)
	path := "/api/v1/agent-sessions/"
	status, out := e.do(t, http.MethodPatch, path+chat.ID, agentToken, map[string]any{"title": "  New name "})
	if status != http.StatusOK || out["title"] != "New name" {
		t.Errorf("rename = %d %v", status, out)
	}
	if status, _ = e.do(t, http.MethodPatch, path+chat.ID, agentToken, map[string]any{"title": "  "}); status != http.StatusUnprocessableEntity {
		t.Errorf("blank title = %d, want 422", status)
	}
	if status, _ = e.do(t, http.MethodPatch, path+task.ID, agentToken, map[string]any{"title": "x"}); status != http.StatusUnprocessableEntity {
		t.Errorf("rename task session = %d, want 422", status)
	}
	if status, _ = e.do(t, http.MethodPatch, path+"nope", agentToken, map[string]any{"title": "x"}); status != http.StatusNotFound {
		t.Errorf("rename unknown = %d, want 404", status)
	}
	off := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	if status, _ = off.do(t, http.MethodPatch, path+chat.ID, "", map[string]any{"title": "x"}); status != http.StatusForbidden {
		t.Errorf("rename without token = %d, want 403", status)
	}
}

func TestMarkAgentChatDone(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	chat := e.chatSession(t, "q")
	task := e.liveSession(t)
	path := "/api/v1/agent-sessions/"
	status, out := e.do(t, http.MethodPatch, path+chat.ID, agentToken, map[string]any{"done": true})
	if status != http.StatusOK || out["done"] != true {
		t.Errorf("done = %d %v", status, out)
	}
	if status, out = e.do(t, http.MethodPatch, path+chat.ID, agentToken, map[string]any{"done": false}); status != http.StatusOK || out["done"] != false {
		t.Errorf("reopen = %d %v", status, out)
	}
	if status, _ = e.do(t, http.MethodPatch, path+chat.ID, agentToken, map[string]any{}); status != http.StatusUnprocessableEntity {
		t.Errorf("empty patch = %d, want 422", status)
	}
	if status, _ = e.do(t, http.MethodPatch, path+task.ID, agentToken, map[string]any{"done": true}); status != http.StatusUnprocessableEntity {
		t.Errorf("done of a task session = %d, want 422", status)
	}
}

func TestDeleteAgentChat(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueueGrace(t, nil, q, hostPlayedGrace)
	chat := e.chatSession(t, "bye")
	task := e.liveSession(t)
	var stops []string
	var mu sync.Mutex
	e.playHost(t, q, chat.ID, &stops, &mu)
	path := "/api/v1/agent-sessions/"
	if status, _ := e.do(t, http.MethodDelete, path+task.ID, agentToken, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("delete task session = %d, want 422", status)
	}
	if cmds := q.Poll(t.Context(), task.ID, 10*time.Millisecond); len(cmds) != 0 {
		t.Errorf("task session host got %+v", cmds)
	}
	off := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	if status, _ := off.do(t, http.MethodDelete, path+chat.ID, "", nil); status != http.StatusForbidden {
		t.Errorf("delete without token = %d, want 403", status)
	}
	if status, _ := e.do(t, http.MethodDelete, path+chat.ID, agentToken, nil); status != http.StatusNoContent {
		t.Fatalf("delete chat = %d", status)
	}
	mu.Lock()
	if !slices.Contains(stops, "stop") {
		t.Errorf("host commands = %v, want a stop", stops)
	}
	mu.Unlock()
	if status, _ := e.do(t, http.MethodGet, path+chat.ID, agentToken, nil); status != http.StatusNotFound {
		t.Errorf("get deleted chat = %d, want 404", status)
	}
	if status, _ := e.do(t, http.MethodDelete, path+chat.ID, agentToken, nil); status != http.StatusNotFound {
		t.Errorf("delete again = %d, want 404", status)
	}
}

func TestDeleteChatEndsStream(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueueGrace(t, nil, q, hostPlayedGrace)
	chat := e.chatSession(t, "stream")
	e.playHost(t, q, chat.ID, nil, nil)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.url+"/api/v1/agent-sessions/"+chat.ID+"/stream", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	br := bufio.NewReader(resp.Body)
	// The catch-up frame proves the handler subscribed.
	if line, err := br.ReadString('\n'); err != nil || !strings.HasPrefix(line, "event: ") {
		t.Fatalf("first line = %q, %v", line, err)
	}
	if status, _ := e.do(t, http.MethodDelete, "/api/v1/agent-sessions/"+chat.ID, agentToken, nil); status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, br); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end after the chat was deleted")
	}
}

// A chat has no task, worktree or branch, so the endpoints built on those
// answer 422 and the rest of /agent-sessions/{sid} works as for a task session.
func TestChatSessionEndpoints(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueueGrace(t, nil, q, hostPlayedGrace)
	chat := e.chatSession(t, "ask")
	base := "/api/v1/agent-sessions/" + chat.ID
	if _, err := e.st.AppendAgentEvents(t.Context(), chat.ID, []model.AgentEvent{
		{Seq: 1, Source: "claude", Type: "assistant", Payload: json.RawMessage(`{"type":"assistant"}`)}}); err != nil {
		t.Fatal(err)
	}
	t.Run("poll commands", func(t *testing.T) {
		if status, _ := e.do(t, http.MethodGet, base+"/commands?wait=0s", agentToken, nil); status != http.StatusOK {
			t.Errorf("poll = %d", status)
		}
	})
	e.playHost(t, q, chat.ID, nil, nil)
	for _, tc := range []struct {
		name, method, path string
		body               any
		want               int
	}{
		{"get", http.MethodGet, base, nil, http.StatusOK},
		{"events", http.MethodGet, base + "/events", nil, http.StatusOK},
		{"messages", http.MethodPost, base + "/messages", map[string]any{"text": "hi"}, http.StatusNoContent},
		{"interrupt", http.MethodPost, base + "/interrupt", nil, http.StatusNoContent},
		{"answers", http.MethodPost, base + "/answers", map[string]any{"request_id": "r", "behavior": "allow"}, http.StatusNoContent},
		{"host", http.MethodGet, base + "/host", nil, http.StatusOK},
		{"upload events", http.MethodPost, base + "/events", map[string]any{
			"events": []map[string]any{{"seq": 2, "source": "claude", "type": "assistant", "payload": map[string]any{"type": "assistant"}}}}, http.StatusOK},
		{"changes", http.MethodGet, base + "/changes", nil, http.StatusUnprocessableEntity},
		{"files", http.MethodGet, base + "/files", nil, http.StatusUnprocessableEntity},
		{"cancel auto resume", http.MethodDelete, base + "/auto-resume", nil, http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if status, out := e.do(t, tc.method, tc.path, agentToken, tc.body); status != tc.want {
				t.Errorf("%s %s = %d %v, want %d", tc.method, tc.path, status, out, tc.want)
			}
		})
	}
	t.Run("stream", func(t *testing.T) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.url+base+"/stream", nil)
		req.Header.Set("Authorization", "Bearer "+agentToken)
		resp, err := testHTTPClient(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("stream = %d", resp.StatusCode)
		}
	})
	t.Run("attention", func(t *testing.T) {
		status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/attention", agentToken, nil)
		if status != http.StatusOK || out["items"] == nil {
			t.Errorf("attention = %d %v", status, out)
		}
	})
	t.Run("rate limit and status", func(t *testing.T) {
		for _, p := range []string{"/rate-limit", "/status"} {
			if status, _ := e.do(t, http.MethodGet, "/api/v1/agent-sessions"+p, agentToken, nil); status != http.StatusOK {
				t.Errorf("%s = %d", p, status)
			}
		}
	})
	t.Run("no preview url", func(t *testing.T) {
		_, out := e.do(t, http.MethodGet, base, agentToken, nil)
		if out["preview_url"] != nil {
			t.Errorf("preview_url = %v, want none", out["preview_url"])
		}
	})
}

// chatServer is a server whose manager spawns with spawn, over project MOD.
func chatServer(t *testing.T, spawn func(*agent.Manager, string) (agent.HostProcess, error)) *agentAPIEnv {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var m *agent.Manager
	m = agent.NewManager(st, agent.ManagerConfig{StartWait: 5 * time.Second, StopGrace: 200 * time.Millisecond, HelpDir: filepath.Join(t.TempDir(), "help"),
		Spawn: func(sid string) (agent.HostProcess, error) { return spawn(m, sid) }})
	h := server.New(st, server.Options{Version: "test", Token: agentToken, Agent: m})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	repo := t.TempDir()
	if _, err := st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	return &agentAPIEnv{st: st, url: ts.URL, handler: h}
}

func TestStartProjectChatFailsWith502(t *testing.T) {
	t.Parallel()
	e := chatServer(t, func(*agent.Manager, string) (agent.HostProcess, error) {
		return agent.HostProcess{}, io.ErrClosedPipe
	})
	status, out := e.do(t, http.MethodPost, "/api/v1/projects/MOD/chats", agentToken, map[string]any{"prompt": "hello"})
	if status != http.StatusBadGateway || !strings.Contains(out["detail"].(string), "start host") {
		t.Errorf("failed start = %d %v, want 502 with the reason", status, out)
	}
}

func TestStartProjectChatSucceeds(t *testing.T) {
	t.Parallel()
	e := chatServer(t, func(m *agent.Manager, sid string) (agent.HostProcess, error) {
		// Play the host: claude's system/init arrives right after the spawn.
		go func() {
			_, _ = m.AppendEvents(context.Background(), sid, []model.AgentEvent{
				{Seq: 1, Source: "claude", Type: "system/init", Payload: json.RawMessage(`{"type":"system"}`)}})
		}()
		return agent.HostProcess{}, nil
	})
	status, out := e.do(t, http.MethodPost, "/api/v1/projects/MOD/chats", agentToken,
		map[string]any{"prompt": "What does this do?", "model": "sonnet", "effort": "low"})
	if status != http.StatusOK || out["kind"] != "chat" || out["title"] != "What does this do?" || out["task_id"] != nil {
		t.Errorf("start chat = %d %v", status, out)
	}
}

func TestStartAndListHelpChat(t *testing.T) {
	t.Parallel()
	e := chatServer(t, initHost)
	const path = "/api/v1/help-chats"
	if status, _ := e.do(t, http.MethodPost, path, agentToken, map[string]any{"prompt": "  "}); status != http.StatusUnprocessableEntity {
		t.Errorf("blank prompt = %d, want 422", status)
	}
	status, out := e.do(t, http.MethodPost, path, agentToken, map[string]any{"prompt": "How do I configure the port?"})
	if status != http.StatusOK || out["kind"] != "chat" || out["help"] != true || out["project_id"] != "" || out["task_id"] != nil {
		t.Fatalf("start help chat = %d %v", status, out)
	}
	id := out["id"].(string)
	status, out = e.do(t, http.MethodGet, path, agentToken, nil)
	items, _ := out["items"].([]any)
	if status != http.StatusOK || len(items) != 1 || items[0].(map[string]any)["id"] != id {
		t.Errorf("help chats = %d %v", status, out)
	}
	// It is not one of the project's chats.
	status, out = e.do(t, http.MethodGet, "/api/v1/projects/MOD/chats", agentToken, nil)
	if items, _ := out["items"].([]any); status != http.StatusOK || len(items) != 0 {
		t.Errorf("project chats = %d %v, want none", status, out)
	}
}

func TestDeleteAgentChatWithoutHost(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	stale := time.Now().Add(-5 * time.Minute)
	for name, state := range map[string]model.AgentState{"stopped": model.AgentStopped, "failed": model.AgentFailed, "running": model.AgentRunning} {
		chat := e.chatSession(t, name)
		if err := e.st.UpdateAgentSession(t.Context(), chat.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &stale}); err != nil {
			t.Fatal(err)
		}
		path := "/api/v1/agent-sessions/" + chat.ID
		if status, _ := e.do(t, http.MethodDelete, path, agentToken, nil); status != http.StatusNoContent {
			t.Errorf("%s: delete = %d, want 204", name, status)
		}
		if status, _ := e.do(t, http.MethodDelete, path, agentToken, nil); status != http.StatusNotFound {
			t.Errorf("%s: second delete = %d, want 404", name, status)
		}
	}
}

func TestMergeEndpointRejects(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	body := func(urls ...string) map[string]any { return map[string]any{"merge": urls} }

	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", "", body("https://github.com/o/r/pull/9")); status != http.StatusUnauthorized {
		t.Errorf("merge without token = %d", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", agentToken, body()); status != http.StatusUnprocessableEntity {
		t.Errorf("merge with an empty list = %d", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", agentToken, body("https://github.com/o/r/pull/9")); status != http.StatusUnprocessableEntity {
		t.Errorf("merge with an unlisted PR = %d", status)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.State == model.AgentFinished {
		t.Error("a rejected merge finished the session")
	}
}

// blockingMergeGitHub holds Merge until released, so a second request can meet
// the task lock.
type blockingMergeGitHub struct {
	fakeMergeGitHub
	entered chan struct{}
	release chan struct{}
}

func (b blockingMergeGitHub) Merge(context.Context, string, string) error {
	b.entered <- struct{}{}
	<-b.release
	return nil
}

// mergeOnlyEnv has a live session on MOD-1 with pull request 7 recorded and a
// server whose GitHub is gh.
func mergeOnlyEnv(t *testing.T, gh agent.GitHub, watch func(*store.Store) *prwatch.Watcher) (*agentAPIEnv, string) {
	t.Helper()
	ctx := t.Context()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	repo := t.TempDir()
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	e := &agentAPIEnv{st: st}
	e.liveSession(t)
	const pr = "https://github.com/o/r/pull/7"
	if _, err := st.LinkPullRequest(ctx, "tester", model.DisplayID{Prefix: "MOD", Number: 1}, model.LinkPullRequestInput{URL: pr, Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	var w *prwatch.Watcher
	if watch != nil {
		w = watch(st)
	}
	h := server.New(st, server.Options{Version: "test", Token: agentToken, PRWatch: w,
		Agent: agent.NewManager(st, agent.ManagerConfig{StopGrace: 200 * time.Millisecond, GitHub: gh,
			Spawn: func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }})})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	e.url = ts.URL
	return e, pr
}

// Merging leaves the pull request unwatched like finishing does, so the server
// checks it once; the session and the task status stay as they were.
func TestMergeChecksMergedPullRequestsAndKeepsSession(t *testing.T) {
	t.Parallel()
	chk := &fakePRChecker{c: model.PRCheck{State: "MERGED", Checks: "passing", Mergeable: "UNKNOWN"}}
	e, pr := mergeOnlyEnv(t, fakeMergeGitHub{}, func(st *store.Store) *prwatch.Watcher {
		return prwatch.New(t.Context(), st, chk, time.Now)
	})
	before, _ := e.st.GetTask(t.Context(), model.DisplayID{Prefix: "MOD", Number: 1})

	status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", agentToken, map[string]any{"merge": []string{pr}})
	if status != http.StatusOK {
		t.Fatalf("merge = %d %v", status, out)
	}
	if m, _ := out["merged"].([]any); len(m) != 1 || m[0] != pr {
		t.Errorf("merged = %v", out["merged"])
	}
	if task, _ := out["task"].(map[string]any); task == nil || task["status_name"] != before.StatusName {
		t.Errorf("task = %v", out["task"])
	}
	sessions, _ := e.st.GetTask(t.Context(), model.DisplayID{Prefix: "MOD", Number: 1})
	for _, s := range sessions.AgentSessions {
		if s.State == model.AgentFinished {
			t.Errorf("session %s finished by a merge", s.ID)
		}
	}
	chk.waitChecked(t)
	if got := chk.seen(); len(got) != 1 || got[0] != pr {
		t.Errorf("checked = %v, want [%s]", got, pr)
	}
}

// failingMergeGitHub reports every pull request as mergeable but fails the merge.
type failingMergeGitHub struct{ fakeMergeGitHub }

func (failingMergeGitHub) Merge(context.Context, string, string) error { return errors.New("boom") }

// When the first merge fails nothing is merged, and the 502 must say so with
// an empty list, not null.
func TestMergeFirstFailureReportsEmptyMerged(t *testing.T) {
	t.Parallel()
	e, pr := mergeOnlyEnv(t, failingMergeGitHub{}, nil)
	status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", agentToken, map[string]any{"merge": []string{pr}})
	if status != http.StatusBadGateway {
		t.Fatalf("merge = %d %v", status, out)
	}
	if m, ok := out["merged"].([]any); !ok || len(m) != 0 {
		t.Errorf("merged = %#v, want []", out["merged"])
	}
}

func TestMergeRefusedWhileAnotherRuns(t *testing.T) {
	t.Parallel()
	gh := blockingMergeGitHub{entered: make(chan struct{}, 1), release: make(chan struct{})}
	e, pr := mergeOnlyEnv(t, gh, nil)
	done := make(chan int, 1)
	go func() {
		status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", agentToken, map[string]any{"merge": []string{pr}})
		done <- status
	}()
	select {
	case <-gh.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("the first merge never reached gh")
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/merge", agentToken, map[string]any{"merge": []string{pr}}); status != http.StatusConflict {
		t.Errorf("second merge = %d, want 409", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}}); status != http.StatusConflict {
		t.Errorf("finish during a merge = %d, want 409", status)
	}
	close(gh.release)
	if status := <-done; status != http.StatusOK {
		t.Errorf("first merge = %d", status)
	}
}

// sessionWithState is a task session of the task with number n (created when
// missing) with a worktree that exists, in state s, whose host was heard just
// now. A task has one live session at a time, so each case uses its own task.
func (e *agentAPIEnv) sessionWithState(t *testing.T, n int, s model.AgentState) *model.AgentSession {
	t.Helper()
	display := "MOD-" + strconv.Itoa(n)
	id, _ := model.ParseDisplayID(display)
	if _, err := e.st.GetTask(t.Context(), id); err != nil {
		if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: display}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ConversationID: "55555555-5555-4555-8555-55555555555" + strconv.Itoa(n%10), WorktreePath: t.TempDir(), Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &s, HostSeenAt: &now}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRestartAgentSession(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueueGrace(t, nil, q, hostPlayedGrace)
	base := "/api/v1/agent-sessions/"

	t.Run("a running session conflicts", func(t *testing.T) {
		running := e.sessionWithState(t, 1, model.AgentRunning)
		if status, out := e.do(t, http.MethodPost, base+running.ID+"/restart", agentToken, nil); status != http.StatusConflict {
			t.Errorf("restart = %d %v, want 409", status, out)
		}
	})
	t.Run("unknown session", func(t *testing.T) {
		if status, _ := e.do(t, http.MethodPost, base+"nope/restart", agentToken, nil); status != http.StatusNotFound {
			t.Errorf("restart = %d, want 404", status)
		}
	})
	t.Run("needs the token", func(t *testing.T) {
		idle := e.sessionWithState(t, 2, model.AgentIdle)
		if status, _ := e.do(t, http.MethodPost, base+idle.ID+"/restart", "", nil); status != http.StatusUnauthorized && status != http.StatusForbidden {
			t.Errorf("restart without a token = %d", status)
		}
	})
	t.Run("a host that does not stop is 503", func(t *testing.T) {
		// Nobody plays the host, so the stop is never answered. It gets its
		// own server with a short StopGrace so the test does not wait long.
		short := newAgentAPIQueue(t, nil, agent.NewQueue())
		idle := short.sessionWithState(t, 1, model.AgentIdle)
		if status, out := short.do(t, http.MethodPost, base+idle.ID+"/restart", agentToken, nil); status != http.StatusServiceUnavailable {
			t.Errorf("restart = %d %v, want 503", status, out)
		}
	})
	t.Run("after_turn accepts a running session", func(t *testing.T) {
		running := e.sessionWithState(t, 3, model.AgentRunning)
		status, out := e.do(t, http.MethodPost, base+running.ID+"/restart", agentToken, map[string]any{"after_turn": true})
		if status != http.StatusNoContent {
			t.Errorf("restart = %d %v, want 204", status, out)
		}
	})
	t.Run("an idle session restarts", func(t *testing.T) {
		idle := e.sessionWithState(t, 4, model.AgentIdle)
		e.playHost(t, q, idle.ID, nil, nil)
		if status, out := e.do(t, http.MethodPost, base+idle.ID+"/restart", agentToken, map[string]any{"after_turn": false}); status != http.StatusNoContent {
			t.Errorf("restart = %d %v, want 204", status, out)
		}
		got, err := e.st.GetAgentSession(t.Context(), idle.ID)
		if err != nil || got.State != model.AgentStarting {
			t.Errorf("session = %+v, %v; want starting", got, err)
		}
	})
}

func TestStopAgentSessionAndWorktreeEndpoints(t *testing.T) {
	t.Parallel()
	e := newAgentAPIQueue(t, nil, agent.NewQueue())
	base := "/api/v1/agent-sessions/"

	t.Run("a running session conflicts", func(t *testing.T) {
		running := e.sessionWithState(t, 1, model.AgentRunning)
		if status, out := e.do(t, http.MethodPost, base+running.ID+"/stop", agentToken, nil); status != http.StatusConflict {
			t.Errorf("stop = %d %v, want 409", status, out)
		}
	})
	t.Run("unknown session", func(t *testing.T) {
		if status, _ := e.do(t, http.MethodPost, base+"nope/stop", agentToken, nil); status != http.StatusNotFound {
			t.Errorf("stop = %d, want 404", status)
		}
	})
	t.Run("the worktree list needs the token", func(t *testing.T) {
		if status, _ := e.do(t, http.MethodGet, "/api/v1/worktrees", "", nil); status != http.StatusUnauthorized && status != http.StatusForbidden {
			t.Errorf("list without a token = %d", status)
		}
	})
	t.Run("the worktree list answers", func(t *testing.T) {
		status, out := e.do(t, http.MethodGet, "/api/v1/worktrees", agentToken, nil)
		if status != http.StatusOK {
			t.Fatalf("list = %d %v, want 200", status, out)
		}
		if _, ok := out["worktrees"].([]any); !ok {
			t.Errorf("worktrees = %v, want an array", out["worktrees"])
		}
	})
	t.Run("a path the list does not hold is 404", func(t *testing.T) {
		body := map[string]any{"path": t.TempDir()}
		for _, op := range []string{"clean", "remove"} {
			if status, out := e.do(t, http.MethodPost, "/api/v1/worktrees/"+op, agentToken, body); status != http.StatusNotFound {
				t.Errorf("%s = %d %v, want 404", op, status, out)
			}
		}
	})
}

// initHost plays the host: claude's system/init arrives right after the spawn.
func initHost(m *agent.Manager, sid string) (agent.HostProcess, error) {
	go func() {
		_, _ = m.AppendEvents(context.Background(), sid, []model.AgentEvent{
			{Seq: 1, Source: "claude", Type: "system/init", Payload: json.RawMessage(`{"type":"system"}`)}})
	}()
	return agent.HostProcess{}, nil
}

func chatServerWithTask(t *testing.T) *agentAPIEnv {
	t.Helper()
	e := chatServer(t, initHost)
	if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestStartProjectChatWithTask(t *testing.T) {
	t.Parallel()
	e := chatServerWithTask(t)
	status, out := e.do(t, http.MethodPost, "/api/v1/projects/MOD/chats", agentToken, map[string]any{"prompt": "x", "task": "MOD-1"})
	if status != http.StatusOK || out["subject_task_id"] == nil {
		t.Fatalf("start = %d %v", status, out)
	}
}

func TestStartProjectChatWithUnknownTask(t *testing.T) {
	t.Parallel()
	e := chatServerWithTask(t)
	for _, task := range []string{"MOD-99", "nonsense"} {
		if status, out := e.do(t, http.MethodPost, "/api/v1/projects/MOD/chats", agentToken, map[string]any{"prompt": "x", "task": task}); status != http.StatusUnprocessableEntity {
			t.Errorf("task %q = %d %v, want 422", task, status, out)
		}
	}
}

func TestListProjectChatsFilterByTask(t *testing.T) {
	t.Parallel()
	e := chatServerWithTask(t)
	for _, body := range []map[string]any{{"prompt": "plain"}, {"prompt": "about", "task": "MOD-1"}} {
		if status, out := e.do(t, http.MethodPost, "/api/v1/projects/MOD/chats", agentToken, body); status != http.StatusOK {
			t.Fatalf("start = %d %v", status, out)
		}
	}
	status, out := e.do(t, http.MethodGet, "/api/v1/projects/MOD/chats?task=MOD-1", agentToken, nil)
	items, _ := out["items"].([]any)
	if status != http.StatusOK || len(items) != 1 {
		t.Fatalf("list = %d %v", status, out)
	}
	if got := items[0].(map[string]any)["task"]; got != "MOD-1" {
		t.Errorf("task = %v, want MOD-1", got)
	}
	if _, out := e.do(t, http.MethodGet, "/api/v1/projects/MOD/chats", agentToken, nil); len(out["items"].([]any)) != 2 {
		t.Errorf("unfiltered list = %v", out)
	}
}

func TestCloseTaskNeedsConfirmationForRunningTurn(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueueGrace(t, nil, q, 100*time.Millisecond)
	a := e.liveSession(t)

	status, out := e.do(t, http.MethodPatch, "/api/v1/tasks/MOD-1", agentToken, map[string]any{"status": "Done"})
	if status != http.StatusConflict {
		t.Fatalf("close with a turn running = %d %v", status, out)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.State != model.AgentRunning {
		t.Errorf("a refused close changed the session to %s", got.State)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if d, _ := e.st.GetTask(t.Context(), id); d.StatusCategory.IsFinished() {
		t.Error("a refused close moved the task")
	}

	status, out = e.do(t, http.MethodPatch, "/api/v1/tasks/MOD-1", agentToken, map[string]any{"status": "Done", "stop_sessions": true})
	if status != http.StatusOK {
		t.Fatalf("confirmed close = %d %v", status, out)
	}
	cmds := q.Poll(t.Context(), a.ID, time.Second)
	if len(cmds) != 1 || cmds[0].Kind != "stop" {
		t.Errorf("commands = %+v, want one stop", cmds)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := e.st.GetAgentSession(t.Context(), a.ID)
		if got.State == model.AgentFinished {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session is %s, want finished", got.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRewindAgentSession(t *testing.T) {
	t.Parallel()
	e := newAgentAPIQueueGrace(t, nil, agent.NewQueue(), hostPlayedGrace)
	base := "/api/v1/agent-sessions/"
	body := map[string]any{"text": "fixed"}

	t.Run("a running session conflicts", func(t *testing.T) {
		running := e.sessionWithState(t, 1, model.AgentRunning)
		if status, out := e.do(t, http.MethodPost, base+running.ID+"/rewind", agentToken, body); status != http.StatusConflict {
			t.Errorf("rewind = %d %v, want 409", status, out)
		}
	})
	t.Run("unknown session", func(t *testing.T) {
		if status, _ := e.do(t, http.MethodPost, base+"nope/rewind", agentToken, body); status != http.StatusNotFound {
			t.Errorf("rewind = %d, want 404", status)
		}
	})
	t.Run("needs the token", func(t *testing.T) {
		idle := e.sessionWithState(t, 2, model.AgentIdle)
		if status, _ := e.do(t, http.MethodPost, base+idle.ID+"/rewind", "", body); status != http.StatusUnauthorized && status != http.StatusForbidden {
			t.Errorf("rewind without a token = %d", status)
		}
	})
	t.Run("a session without an earlier part to return to is 422", func(t *testing.T) {
		idle := e.sessionWithState(t, 3, model.AgentIdle)
		if status, out := e.do(t, http.MethodPost, base+idle.ID+"/rewind", agentToken, body); status != http.StatusUnprocessableEntity {
			t.Errorf("rewind = %d %v, want 422", status, out)
		}
	})
}

func TestStubRestrictedRepositoryEndpoints(t *testing.T) {
	e := newAgentAPI(t, nil)
	root := t.TempDir()
	manager := agent.NewManager(e.st, agent.ManagerConfig{RestrictedRepoRoot: root})
	h := server.New(e.st, server.Options{Version: "test", AgentStub: true, Agent: manager})
	mode := model.IntegrationLocalMerge
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Integration: &mode}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/tasks/MOD-1/agent-sessions", `{"prompt":"x"}`},
		{"/api/v1/projects/MOD/chats", `{"prompt":"x"}`},
		{"/api/v1/tasks/MOD-1/merge", `{"merge":["branch:feature"]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "data directory") {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestReviewPromptEndpoint(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	path := "/api/v1/tasks/MOD-1/agent-sessions/" + a.ID + "/review-prompt"
	status, body := e.do(t, http.MethodGet, path, agentToken, nil)
	if status != http.StatusOK {
		t.Fatalf("review prompt status = %d, body = %v", status, body)
	}
	prompt, _ := body["prompt"].(string)
	for _, want := range []string{"MOD-1", "add_comment", "git diff"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q: %s", want, prompt)
		}
	}
	if status, _ := e.do(t, http.MethodGet, "/api/v1/tasks/MOD-999/agent-sessions/"+a.ID+"/review-prompt", agentToken, nil); status != http.StatusNotFound {
		t.Errorf("unknown task status = %d", status)
	}
	if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "other"}); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.do(t, http.MethodGet, "/api/v1/tasks/MOD-2/agent-sessions/"+a.ID+"/review-prompt", agentToken, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("other task status = %d", status)
	}
	finished := model.AgentFinished
	if err := e.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &finished}); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.do(t, http.MethodGet, path, agentToken, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("finished session status = %d", status)
	}
}
