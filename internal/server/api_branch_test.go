package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

// doAsAgent is doJSON with an actor header; it sends a request and returns status and body.
func doAsAgent(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fuda-Actor", "claude-code")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestRecordAndRemoveBranchOverHTTP(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	mkTask(t, c, "A")
	url := ts.URL + "/api/v1/tasks/MOD-1/branches"

	status, body := doAsAgent(t, http.MethodPost, url, `{"branch":"feat/x","head_sha":"abcdef1"}`)
	if status != http.StatusCreated {
		t.Fatalf("first POST = %d %s, want 201", status, body)
	}
	var d model.TaskDetail
	if err := json.Unmarshal(body, &d); err != nil || len(d.Branches) != 1 {
		t.Fatalf("detail = %s, %v", body, err)
	}
	b := d.Branches[0]
	if b.Branch != "feat/x" || b.HeadSHA != "abcdef1" || b.Actor != "claude-code" || b.Merge.Stage != model.BranchStageBranch {
		t.Errorf("branch = %+v", b)
	}
	if status, _ = doAsAgent(t, http.MethodPost, url, `{"branch":"feat/x"}`); status != http.StatusOK {
		t.Errorf("second POST = %d, want 200", status)
	}
	for _, bad := range []string{`{"branch":"main"}`, `{"branch":"master"}`, `{"branch":"HEAD"}`, `{"branch":"ok","head_sha":"xyz"}`, `{"branch":""}`} {
		if status, _ = doAsAgent(t, http.MethodPost, url, bad); status != http.StatusUnprocessableEntity {
			t.Errorf("POST %s = %d, want 422", bad, status)
		}
	}
	if status, _ = doAsAgent(t, http.MethodPost, ts.URL+"/api/v1/tasks/MOD-99/branches", `{"branch":"x"}`); status != http.StatusNotFound {
		t.Errorf("unknown task = %d, want 404", status)
	}

	if status, _ = doAsAgent(t, http.MethodDelete, url+"/nope", ""); status != http.StatusNotFound {
		t.Errorf("delete unknown = %d, want 404", status)
	}
	if status, _ = doAsAgent(t, http.MethodDelete, url+"/"+b.ID, ""); status != http.StatusNoContent {
		t.Errorf("delete = %d, want 204", status)
	}
	got, err := c.GetTask(ctx, "MOD-1")
	if err != nil || len(got.Branches) != 0 {
		t.Errorf("after delete = %+v, %v", got, err)
	}
}

func TestProjectIntegrationOverHTTP(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	p, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "INT", Name: "Int"})
	if err != nil || p.Integration != model.IntegrationPR {
		t.Fatalf("create = %+v, %v", p, err)
	}
	lm, bad := model.IntegrationLocalMerge, "squash"
	up, err := c.UpdateProject(ctx, "INT", model.UpdateProjectInput{Integration: &lm})
	if err != nil || up.Integration != lm {
		t.Fatalf("update = %+v, %v", up, err)
	}
	got, err := c.GetProject(ctx, "INT")
	if err != nil || got.Integration != lm {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := c.UpdateProject(ctx, "INT", model.UpdateProjectInput{Integration: &bad}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("update bad: err = %v, want 422", err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "INB", Name: "Bad", Integration: &bad}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("create bad: err = %v, want 422", err)
	}
}

func TestBranchGraphOverHTTP(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	g, err := c.ProjectBranchGraph(ctx, "mod", 0)
	if err != nil {
		t.Fatal(err)
	}
	// The test project has no repository: a note, not a failure.
	if g.Error == "" || g.Commits == nil || g.Branches == nil || g.Unplaced == nil {
		t.Errorf("graph = %+v", g)
	}
	url := ts.URL + "/api/v1/projects/MOD/branches/graph"
	if status, body := doAsAgent(t, http.MethodGet, url+"?limit=3001", ""); status != http.StatusUnprocessableEntity {
		t.Errorf("limit 3001 = %d %s, want 422", status, body)
	}
	if status, _ := doAsAgent(t, http.MethodGet, ts.URL+"/api/v1/projects/NOPE/branches/graph", ""); status != http.StatusNotFound {
		t.Errorf("unknown project = %d, want 404", status)
	}
}

func TestMergedOverHTTP(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	url := ts.URL + "/api/v1/projects/MOD/merged"
	status, body := doAsAgent(t, http.MethodGet, url+"?from=2026-11-20&to=2026-11-21", "")
	// The test project has no repository: a note, not a failure.
	if status != http.StatusOK || !strings.Contains(string(body), `"from":"2026-11-20"`) || !strings.Contains(string(body), `"items":[]`) {
		t.Errorf("merged = %d %s", status, body)
	}
	if status, body := doAsAgent(t, http.MethodGet, url+"?from=nope", ""); status != http.StatusUnprocessableEntity {
		t.Errorf("bad from = %d %s, want 422", status, body)
	}
	if status, _ := doAsAgent(t, http.MethodGet, ts.URL+"/api/v1/projects/NOPE/merged", ""); status != http.StatusNotFound {
		t.Errorf("unknown project = %d, want 404", status)
	}
}
