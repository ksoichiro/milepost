package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/paseo"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
	"github.com/ksoichiro/fuda/internal/store/storetest"
)

const paseoToken = "secret"

// fakePaseo records calls and returns configured results. When blockTask is
// set, Run for that task waits on release after signalling entered.
type fakePaseo struct {
	mu        sync.Mutex
	calls     []string
	runs      []paseo.RunInput
	providers []paseo.Provider
	provErr   error
	runErr    error
	agentID   string
	onRun     func()
	renameErr error

	blockTask string
	entered   chan struct{}
	release   chan struct{}
}

func newFakePaseo() *fakePaseo {
	return &fakePaseo{
		agentID:   "agent-1",
		providers: []paseo.Provider{{ID: "claude", Label: "Claude", DefaultMode: "auto", Models: []paseo.Model{}}},
		entered:   make(chan struct{}, 4),
		release:   make(chan struct{}),
	}
}

func (f *fakePaseo) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakePaseo) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakePaseo) Providers(context.Context) ([]paseo.Provider, error) {
	f.record("providers")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.provErr != nil {
		err := f.provErr
		f.provErr = nil // only the first call fails
		return nil, err
	}
	return f.providers, nil
}

func (f *fakePaseo) EnsureProject(_ context.Context, path string) error {
	f.record("ensure " + path)
	return nil
}

func (f *fakePaseo) Run(_ context.Context, in paseo.RunInput) (string, error) {
	f.record("run")
	f.mu.Lock()
	f.runs = append(f.runs, in)
	f.mu.Unlock()
	if f.blockTask != "" && in.Labels["fuda_task"] == f.blockTask {
		f.entered <- struct{}{}
		<-f.release
	}
	if f.onRun != nil {
		f.onRun()
	}
	if f.runErr != nil {
		return "", f.runErr
	}
	return f.agentID, nil
}

func (f *fakePaseo) Open(_ context.Context, agentID string) error {
	f.record("open " + agentID)
	return nil
}

func (f *fakePaseo) RenameWorkspace(_ context.Context, agentID, title string) error {
	f.record("rename " + agentID + " " + title)
	return f.renameErr
}

type paseoEnv struct {
	ts *httptest.Server
	c  *client.Client
	st *store.Store
}

func newPaseoServer(t *testing.T, opts server.Options) *paseoEnv {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	opts.Version = "test"
	ts := httptest.NewServer(server.New(st, opts))
	t.Cleanup(ts.Close)
	return &paseoEnv{ts: ts, c: client.New(ts.URL, "tester", opts.Token), st: st}
}

// call sends a request with the token and returns the status and the decoded body.
func (e *paseoEnv) call(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	status, out, err := e.do(method, path, body)
	if err != nil {
		t.Fatal(err)
	}
	return status, out
}

// do is call without testing.T, so it is safe to use from other goroutines.
func (e *paseoEnv) do(method, path string, body any) (int, map[string]any, error) {
	rd := bytes.NewReader(nil)
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+paseoToken)
	req.Header.Set("X-Fuda-Actor", "tester")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out, nil
}

func (e *paseoEnv) seed(t *testing.T, prefix, repoPath string) string {
	t.Helper()
	ctx := context.Background()
	in := model.CreateProjectInput{Prefix: prefix, Name: prefix}
	if repoPath != "" {
		in.RepoPath = &repoPath
	}
	if _, err := e.c.CreateProject(ctx, in); err != nil {
		t.Fatal(err)
	}
	todo := "Todo"
	task, err := e.c.CreateTask(ctx, prefix, model.CreateTaskInput{Title: "Fix the thing", Status: &todo})
	if err != nil {
		t.Fatal(err)
	}
	return task.DisplayID
}

func TestPaseoStatus(t *testing.T) {
	for _, tc := range []struct {
		name      string
		opts      server.Options
		available bool
		reason    string
	}{
		{"no token", server.Options{Paseo: newFakePaseo()}, false, "Starting agents requires a server token"},
		{"no runner", server.Options{Token: paseoToken, PaseoReason: "Paseo CLI not found: x"}, false, "Paseo CLI not found: x"},
		{"both", server.Options{Token: paseoToken, Paseo: newFakePaseo()}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPaseoServer(t, tc.opts)
			status, body := e.call(t, http.MethodGet, "/api/v1/paseo/status", nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d, body %v", status, body)
			}
			if body["available"] != tc.available || body["reason"] != tc.reason {
				t.Errorf("body = %v", body)
			}
		})
	}
}

func TestPaseoEndpointsRequireToken(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/paseo/providers"},
		{http.MethodPost, "/api/v1/tasks/" + id + "/paseo-start"},
		{http.MethodPost, "/api/v1/paseo/agents/abc/open"},
	} {
		var body any
		if r.method == http.MethodPost {
			body = map[string]string{"prompt": "go"}
		}
		status, out := e.call(t, r.method, r.path, body)
		if status != http.StatusForbidden || out["detail"] != "Starting agents requires a server token" {
			t.Errorf("%s %s = %d %v", r.method, r.path, status, out)
		}
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("calls = %v", calls)
	}
}

func TestPaseoEndpointsWithoutRunnerAre503(t *testing.T) {
	e := newPaseoServer(t, server.Options{Token: paseoToken, PaseoReason: "Paseo CLI not found: x"})
	status, out := e.call(t, http.MethodGet, "/api/v1/paseo/providers", nil)
	if status != http.StatusServiceUnavailable || out["detail"] != "Paseo CLI not found: x" {
		t.Errorf("providers = %d %v", status, out)
	}
}

func TestPaseoProvidersCached(t *testing.T) {
	f := newFakePaseo()
	f.provErr = &paseo.Error{Message: "daemon down"}
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})

	status, out := e.call(t, http.MethodGet, "/api/v1/paseo/providers", nil)
	if status != http.StatusServiceUnavailable || out["detail"] != "daemon down" {
		t.Fatalf("first = %d %v", status, out)
	}
	for i := range 2 {
		status, _ := e.call(t, http.MethodGet, "/api/v1/paseo/providers", nil)
		if status != http.StatusOK {
			t.Fatalf("get %d = %d", i, status)
		}
	}
	if n := len(f.Calls()); n != 2 {
		t.Errorf("Providers calls = %d, want 2 (failure not cached, success cached)", n)
	}
}

func TestPaseoProvidersBody(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	resp, err := http.NewRequest(http.MethodGet, e.ts.URL+"/api/v1/paseo/providers", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Header.Set("Authorization", "Bearer "+paseoToken)
	r, err := http.DefaultClient.Do(resp)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	var got []paseo.Provider
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "claude" || got[0].DefaultMode != "auto" {
		t.Errorf("providers = %+v", got)
	}
}

func TestPaseoStartRecordsAndMoves(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	repo := t.TempDir()
	id := e.seed(t, "PA", repo)

	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "do it", "provider": "claude"})
	if status != http.StatusOK {
		t.Fatalf("status = %d %v", status, out)
	}
	if out["agent_id"] != "agent-1" {
		t.Errorf("agent_id = %v", out["agent_id"])
	}
	task, _ := out["task"].(map[string]any)
	if task["status_name"] != "In Progress" {
		t.Errorf("status_name = %v", task["status_name"])
	}
	comments, _ := task["comments"].([]any)
	want := "Started in Paseo: agent `agent-1` (claude / default / default), new worktree of `" + repo + "`."
	if len(comments) != 1 || comments[0].(map[string]any)["body"] != want {
		t.Errorf("comments = %v, want %q", comments, want)
	}
	if calls := f.Calls(); len(calls) != 3 || calls[0] != "ensure "+repo || calls[1] != "run" || calls[2] != "rename agent-1 "+id+" Fix the thing" {
		t.Errorf("calls = %v", calls)
	}
	f.mu.Lock()
	in := f.runs[0]
	f.mu.Unlock()
	if in.Title != id+" Fix the thing" || in.Labels["fuda_task"] != id || in.Cwd != repo || in.Prompt != "do it" || in.Provider != "claude" || in.Model != "" {
		t.Errorf("run input = %+v", in)
	}
}

func TestPaseoStartRenameFailureStillSucceeds(t *testing.T) {
	f := newFakePaseo()
	f.renameErr = errors.New("no workspace")
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusOK || out["agent_id"] != "agent-1" {
		t.Fatalf("status = %d %v", status, out)
	}
	task, _ := out["task"].(map[string]any)
	if task["status_name"] != "In Progress" {
		t.Errorf("status_name = %v", task["status_name"])
	}
}

func TestPaseoStartPassesModeAndNamesItInComment(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	repo := t.TempDir()
	id := e.seed(t, "PA", repo)
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start",
		map[string]string{"prompt": "go", "provider": "claude", "model": "m", "thinking": "high", "mode": "plan"})
	if status != http.StatusOK {
		t.Fatalf("status = %d %v", status, out)
	}
	task, _ := out["task"].(map[string]any)
	comments, _ := task["comments"].([]any)
	want := "Started in Paseo: agent `agent-1` (claude / m / high / plan), new worktree of `" + repo + "`."
	if len(comments) != 1 || comments[0].(map[string]any)["body"] != want {
		t.Errorf("comments = %v, want %q", comments, want)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.runs[0].Mode != "plan" {
		t.Errorf("mode = %q", f.runs[0].Mode)
	}
}

func TestPaseoStartMissingRepoDirIs422(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	id := e.seed(t, "PA", repo)
	if err := os.Remove(repo); err != nil {
		t.Fatal(err)
	}
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d %v", status, out)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("calls = %v", calls)
	}
}

func TestPaseoStartNoRepoPathIs422(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", "")
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusUnprocessableEntity || len(f.Calls()) != 0 {
		t.Errorf("status = %d %v, calls %v", status, out, f.Calls())
	}
}

func TestPaseoStartFinishedIs422(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	done := "Done"
	if _, err := e.c.UpdateTask(context.Background(), id, model.UpdateTaskInput{Status: &done}); err != nil {
		t.Fatal(err)
	}
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusUnprocessableEntity || len(f.Calls()) != 0 {
		t.Errorf("status = %d %v, calls %v", status, out, f.Calls())
	}
}

func TestPaseoStartUnknownTaskIs404(t *testing.T) {
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: newFakePaseo()})
	e.seed(t, "PA", t.TempDir())
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/PA-99/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusNotFound {
		t.Errorf("status = %d %v", status, out)
	}
}

func TestPaseoStartBlankPromptIs422(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "  \n"})
	if status != http.StatusUnprocessableEntity || len(f.Calls()) != 0 {
		t.Errorf("status = %d %v, calls %v", status, out, f.Calls())
	}
}

func TestPaseoStartPaseoErrorIs502(t *testing.T) {
	f := newFakePaseo()
	f.runErr = &paseo.Error{Message: "daemon down"}
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusBadGateway || out["detail"] != "daemon down" {
		t.Errorf("status = %d %v", status, out)
	}
	d, err := e.c.GetTask(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Todo" || len(d.Comments) != 0 {
		t.Errorf("task changed: %s, %d comments", d.StatusName, len(d.Comments))
	}
}

func TestPaseoStartOtherErrorIs502(t *testing.T) {
	f := newFakePaseo()
	f.runErr = errors.New("context deadline exceeded")
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusBadGateway {
		t.Errorf("status = %d %v", status, out)
	}
}

func TestPaseoStartStoreFailureKeepsAgentID(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	f.onRun = func() { _ = e.st.Close() }
	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d %v", status, out)
	}
	if out["agent_id"] != "agent-1" || out["detail"] != "agent started, but the task was not updated" {
		t.Errorf("body = %v", out)
	}
}

func TestPaseoStartConcurrentIs409(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	id := e.seed(t, "PA", t.TempDir())
	other := e.seed(t, "PB", t.TempDir())
	f.blockTask = id

	type result struct {
		status int
		err    error
	}
	first := make(chan result, 1)
	go func() {
		status, _, err := e.do(http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
		first <- result{status, err}
	}()
	select {
	case <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first run did not start")
	}

	status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusConflict {
		t.Errorf("second = %d %v", status, out)
	}
	status, out = e.call(t, http.MethodPost, "/api/v1/tasks/"+other+"/paseo-start", map[string]string{"prompt": "go"})
	if status != http.StatusOK {
		t.Errorf("other task = %d %v", status, out)
	}

	close(f.release)
	if r := <-first; r.err != nil || r.status != http.StatusOK {
		t.Errorf("first = %d, %v", r.status, r.err)
	}
	f.mu.Lock()
	runs := len(f.runs)
	f.mu.Unlock()
	if runs != 2 {
		t.Errorf("runs = %d, want 2", runs)
	}
	// The lock is released: a later start on the same task is allowed.
	if status, out := e.call(t, http.MethodPost, "/api/v1/tasks/"+id+"/paseo-start", map[string]string{"prompt": "go"}); status != http.StatusOK {
		t.Errorf("after release = %d %v", status, out)
	}
}

func TestPaseoOpen(t *testing.T) {
	f := newFakePaseo()
	e := newPaseoServer(t, server.Options{Token: paseoToken, Paseo: f})
	status, out := e.call(t, http.MethodPost, "/api/v1/paseo/agents/abc/open", nil)
	if status != http.StatusNoContent {
		t.Errorf("status = %d %v", status, out)
	}
	if calls := f.Calls(); len(calls) != 1 || calls[0] != "open abc" {
		t.Errorf("calls = %v", calls)
	}
}
