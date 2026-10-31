package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
)

type agentAPIEnv struct {
	st  *store.Store
	url string
}

// newAgentAPI starts a server over a store with project MOD (repo path set)
// and task MOD-1.
func newAgentAPI(t *testing.T, mod func(*server.Options)) *agentAPIEnv {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	o := server.Options{Version: "test", Token: agentToken,
		Agent: agent.NewManager(st, agent.ManagerConfig{Spawn: func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }})}
	if mod != nil {
		mod(&o)
	}
	ts := httptest.NewServer(server.New(st, o))
	t.Cleanup(ts.Close)
	ctx := t.Context()
	repo := t.TempDir()
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	return &agentAPIEnv{st: st, url: ts.URL}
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
	if status != http.StatusOK || out["available"] != false || out["reason"] != "Agent sessions require a server token" {
		t.Errorf("status = %d %v", status, out)
	}

	e = newAgentAPI(t, nil)
	status, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", agentToken, nil)
	if status != http.StatusOK || out["available"] != true || out["reason"] != "" {
		t.Errorf("with token: status = %d %v", status, out)
	}

	e = newAgentAPI(t, func(o *server.Options) { o.AgentReason = "git not found" })
	_, out = e.do(t, http.MethodGet, "/api/v1/agent-sessions/status", agentToken, nil)
	if out["available"] != false || out["reason"] != "git not found" {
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
