package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/prwatch"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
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
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// No host answers a stop here, so finishing a live session gives up on it
	// after StopGrace; keep that short.
	o := server.Options{Version: "test", Token: agentToken,
		Agent: agent.NewManager(st, agent.ManagerConfig{Queue: q, StopGrace: 200 * time.Millisecond,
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
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAgentStatusNeedsToken(t *testing.T) {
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
	e := newAgentAPI(t, func(o *server.Options) { o.Token = ""; o.AgentStub = true })
	status, out := e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", "", nil)
	if status != http.StatusOK || out["available"] != true || out["reason"] != "" {
		t.Errorf("status = %d %v", status, out)
	}
}

func TestStartRejectsBadMode(t *testing.T) {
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
	e := newAgentAPI(t, nil)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ClaudeSessionID: "33333333-3333-4333-8333-333333333333", WorktreePath: "/tmp/wt", Branch: "b", Prompt: "p"})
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
		ClaudeSessionID: "44444444-4444-4444-8444-444444444444", WorktreePath: "/tmp/wt", Branch: "b", Prompt: "p"})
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
}

func TestStreamSendsNewEvents(t *testing.T) {
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.url+"/api/v1/agent-sessions/"+a.ID+"/stream?after=0", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	resp, err := http.DefaultClient.Do(req)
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

func TestDeleteTaskStopsHost(t *testing.T) {
	q := agent.NewQueue()
	e := newAgentAPIQueue(t, nil, q)
	a := e.liveSession(t)
	if status, _ := e.do(t, http.MethodDelete, "/api/v1/tasks/MOD-1", agentToken, nil); status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
	cmds := q.Poll(t.Context(), a.ID, time.Second)
	if len(cmds) != 1 || cmds[0].Kind != "stop" {
		t.Errorf("commands = %+v, want one stop", cmds)
	}
}

func TestStreamEndsWithBaseContext(t *testing.T) {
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
	resp, err := http.DefaultClient.Do(req)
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
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/"+a.ID, agentToken, nil)
	if _, ok := out["preview_url"]; status != http.StatusOK || !ok {
		t.Errorf("session = %d %v", status, out)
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
	e := newAgentAPI(t, nil)
	e.liveSession(t)
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}, "status": "Nope"}); status != http.StatusUnprocessableEntity {
		t.Errorf("unknown status = %d", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", "", map[string]any{"merge": []string{}}); status != http.StatusUnauthorized {
		t.Errorf("without token = %d", status)
	}
	// The live session takes StopGrace to stop, so the first job still runs.
	status, out := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}})
	if status != http.StatusAccepted {
		t.Fatalf("first finish = %d %v", status, out)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/v1/tasks/MOD-1/finish", agentToken, map[string]any{"merge": []string{}}); status != http.StatusConflict {
		t.Errorf("concurrent finish = %d", status)
	}
	waitJob(t, e, out["id"].(string), "succeeded")
}

func TestListAgentJobs(t *testing.T) {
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

func (fakeMergeGitHub) Merge(context.Context, string) error { return nil }

// A merge through Merge and finish leaves the pull request unwatched, so the
// server must check it once to record that it is merged.
func TestFinishChecksMergedPullRequests(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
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
	deadline := time.Now().Add(3 * time.Second)
	for len(chk.seen()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := chk.seen(); len(got) != 1 || got[0] != pr {
		t.Errorf("checked = %v, want [%s]", got, pr)
	}
}

func TestAgentAttentionList(t *testing.T) {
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

func TestCancelAgentAutoResume(t *testing.T) {
	e := newAgentAPI(t, nil)
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(t.Context(), "owner", id, model.NewAgentSession{
		ClaudeSessionID: "44444444-4444-4444-8444-444444444444", WorktreePath: "/tmp/wt", Branch: "b", Prompt: "p"})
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

// markedSession is liveSession with an attention mark set by fuda.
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
	var mgr *agent.Manager
	e := newAgentAPI(t, func(o *server.Options) { mgr = o.Agent })
	a := e.markedSession(t)
	// Fuda's own reactions call Manager.Send directly. Whether the host takes
	// the message does not matter here, only that the mark stays.
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_ = mgr.Send(ctx, a.ID, "fix the build")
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
	e := newAgentAPI(t, nil)
	a := e.markedSession(t)
	e.do(t, http.MethodPost, "/api/v1/agent-sessions/"+a.ID+"/answers", agentToken,
		map[string]any{"request_id": "r", "behavior": "allow"})
	if got := e.attention(t, a.ID); got != "" {
		t.Errorf("attention after POST /answers = %q", got)
	}
}

func TestMergeEndpointRejects(t *testing.T) {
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

func (b blockingMergeGitHub) Merge(context.Context, string) error {
	b.entered <- struct{}{}
	<-b.release
	return nil
}

// mergeOnlyEnv has a live session on MOD-1 with pull request 7 recorded and a
// server whose GitHub is gh.
func mergeOnlyEnv(t *testing.T, gh agent.GitHub, watch func(*store.Store) *prwatch.Watcher) (*agentAPIEnv, string) {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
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
	deadline := time.Now().Add(3 * time.Second)
	for len(chk.seen()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := chk.seen(); len(got) != 1 || got[0] != pr {
		t.Errorf("checked = %v, want [%s]", got, pr)
	}
}

func TestMergeRefusedWhileAnotherRuns(t *testing.T) {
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
