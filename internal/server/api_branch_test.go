package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// doAsAgent is doJSON with an actor header; it sends a request and returns status and body.
func doAsAgent(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Milepost-Actor", "claude-code")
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

// mergeRepo makes a repository whose main has one --no-ff merge and returns
// it with the merge SHA and the SHA of a single-parent commit.
func mergeRepo(t *testing.T) (dir, merge, plain string) {
	t.Helper()
	dir = t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		// -c keeps the developer's signing and hooks out without t.Setenv,
		// which a parallel test cannot use.
		full := append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
		out, err := exec.Command("git", full...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	plain = git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "feat")
	git("commit", "-q", "--allow-empty", "-m", "feat work")
	git("checkout", "-q", "main")
	git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat'", "feat")
	return dir, git("rev-parse", "HEAD"), plain
}

func TestMergedReviewOverHTTP(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	ctx := context.Background()
	dir, merge, plain := mergeRepo(t)
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "REV", Name: "Rev", RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	url := func(prefix, sha string) string {
		return ts.URL + "/api/v1/projects/" + prefix + "/merged/" + sha + "/review"
	}

	status, body := doAsAgent(t, http.MethodPut, url("rev", merge[:10]), `{"verdict":"problem","note":"too big"}`)
	if status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, body)
	}
	var r model.MergedReview
	if err := json.Unmarshal(body, &r); err != nil || r.Verdict != "problem" || r.Note != "too big" || r.Actor != "claude-code" || r.CreatedAt.IsZero() {
		t.Fatalf("review = %s, %v", body, err)
	}
	// The listing carries the mark.
	// A wide range, so that a run across midnight still finds the merge.
	list := ts.URL + "/api/v1/projects/REV/merged?from=2000-01-01&to=" + time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	status, body = doAsAgent(t, http.MethodGet, list, "")
	var l model.MergedList
	if err := json.Unmarshal(body, &l); err != nil || status != http.StatusOK || len(l.Items) != 1 ||
		l.Items[0].Review == nil || l.Items[0].Review.Verdict != "problem" {
		t.Fatalf("list = %d %s, %v", status, body, err)
	}

	for name, tc := range map[string]struct {
		method, url, body string
		want              int
	}{
		"bad verdict":     {http.MethodPut, url("REV", merge), `{"verdict":"maybe"}`, http.StatusUnprocessableEntity},
		"not a merge":     {http.MethodPut, url("REV", plain), `{"verdict":"ok"}`, http.StatusNotFound},
		"unknown sha":     {http.MethodPut, url("REV", strings.Repeat("0", 40)), `{"verdict":"ok"}`, http.StatusNotFound},
		"unknown project": {http.MethodPut, url("NOPE", merge), `{"verdict":"ok"}`, http.StatusNotFound},
		"delete plain":    {http.MethodDelete, url("REV", plain), "", http.StatusNotFound},
		"delete project":  {http.MethodDelete, url("NOPE", merge), "", http.StatusNotFound},
	} {
		if status, body := doAsAgent(t, tc.method, tc.url, tc.body); status != tc.want {
			t.Errorf("%s: %d %s, want %d", name, status, body, tc.want)
		}
	}

	if status, body := doAsAgent(t, http.MethodDelete, url("REV", merge), ""); status != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s", status, body)
	}
	_, body = doAsAgent(t, http.MethodGet, list, "")
	var after model.MergedList
	if err := json.Unmarshal(body, &after); err != nil || len(after.Items) != 1 || after.Items[0].Review != nil {
		t.Fatalf("after delete = %s, %v", body, err)
	}
}

func TestMergedPreventionDraftOverHTTP(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	ctx := context.Background()
	dir, merge, plain := mergeRepo(t)
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "REV", Name: "Rev", RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	url := func(prefix, sha, query string) string {
		return ts.URL + "/api/v1/projects/" + prefix + "/merged/" + sha + "/prevention-draft" + query
	}

	status, body := doAsAgent(t, http.MethodGet, url("rev", merge[:10], "?note=too%20big"), "")
	if status != http.StatusOK {
		t.Fatalf("GET = %d %s", status, body)
	}
	var d model.PreventionDraft
	if err := json.Unmarshal(body, &d); err != nil || d.Title != "Prevent: Merge branch 'feat'" ||
		d.RelatedTo == nil || len(d.RelatedTo) != 0 ||
		!strings.Contains(d.Body, merge) || !strings.Contains(d.Body, "too big") || !strings.Contains(d.Body, "- Branch: `feat`") {
		t.Fatalf("draft = %s, %v", body, err)
	}
	// Reading a draft creates nothing.
	if l, err := c.ListTasks(ctx, model.ListOptions{Query: "project:REV"}); err != nil || len(l.Items) != 0 {
		t.Fatalf("tasks = %+v, %v", l, err)
	}

	for name, tc := range map[string]struct {
		url  string
		want int
	}{
		"not a merge":     {url("REV", plain, ""), http.StatusNotFound},
		"unknown project": {url("NOPE", merge, ""), http.StatusNotFound},
	} {
		if status, body := doAsAgent(t, http.MethodGet, tc.url, ""); status != tc.want {
			t.Errorf("%s: %d %s, want %d", name, status, body, tc.want)
		}
	}
}
