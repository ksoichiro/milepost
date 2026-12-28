package server_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/mcpoauth"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// runnerOrigin is a runner whose checkouts have another origin than the
// server's own disk shows.
type runnerOrigin struct{ runner.Local }

func (runnerOrigin) OriginURL(context.Context, string) string {
	return "https://github.com/runner/r"
}

func TestRemoteOAuthMCP(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "oauth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, p := range []string{"OWNER", "SECRET"} {
		if _, err := st.CreateProject(ctx, "owner", model.CreateProjectInput{Prefix: p, Name: p}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateTask(ctx, "owner", p, model.CreateTaskInput{Title: p + " example"}); err != nil {
			t.Fatal(err)
		}
	}
	repoDir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:o/r.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", repoDir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if _, err := st.UpdateProject(ctx, "owner", "OWNER", model.UpdateProjectInput{RepoPath: &repoDir}); err != nil {
		t.Fatal(err)
	}
	const origin = "https://milepost.example"
	const resource = origin + "/mcp"
	const owner = "owner-test-credential"
	const callback = "http://127.0.0.1:59670/callback"
	o, err := mcpoauth.New(st, origin, owner)
	if err != nil {
		t.Fatal(err)
	}
	h := server.New(st, server.Options{Token: owner, MCPAllowRemote: true, MCPOAuth: o, RepoReader: runnerOrigin{}})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	call := func(method, path, body, contentType, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/mcp", "", "", ""); w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "oauth-protected-resource") {
		t.Fatalf("discovery challenge: %d %v", w.Code, w.Header())
	}
	if w := call("GET", "/.well-known/oauth-protected-resource/mcp", "", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), resource) {
		t.Fatal("missing protected resource")
	}
	if w := call("POST", "/oauth/register", `{"redirect_uris":["https://other.example/callback"]}`, "application/json", ""); w.Code != 400 {
		t.Fatalf("external callback returned %d", w.Code)
	}
	register := func() string {
		t.Helper()
		w := call("POST", "/oauth/register", `{"client_name":"Test client","redirect_uris":["`+callback+`"],"token_endpoint_auth_method":"none"}`, "application/json", "")
		var c struct {
			ID string `json:"client_id"`
		}
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.ID == "" {
			t.Fatalf("register: %d", w.Code)
		}
		return c.ID
	}
	clientID, otherID := register(), register()
	const verifier = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"
	hash := sha256.Sum256([]byte(verifier))
	authParams := url.Values{
		"client_id": {clientID}, "redirect_uri": {callback}, "resource": {resource}, "response_type": {"code"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
		"state": {"test-state"}, "scope": {"tasks:read tasks:write"},
	}
	authorize := func(writable bool) string {
		t.Helper()
		form := url.Values{"owner": {owner}, "projects": {"OWNER"}}
		if writable {
			form.Set("write", "yes")
		}
		w := call("POST", "/oauth/authorize?"+authParams.Encode(), form.Encode(), "application/x-www-form-urlencoded", "")
		loc, err := url.Parse(w.Header().Get("Location"))
		if w.Code != 302 || err != nil || loc.Query().Get("code") == "" || loc.Query().Get("state") != "test-state" {
			t.Fatalf("authorize: %d %s", w.Code, w.Body.String())
		}
		return loc.Query().Get("code")
	}
	type tokens struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Scope   string `json:"scope"`
		Expires int    `json:"expires_in"`
	}
	exchange := func(form url.Values, want int) tokens {
		t.Helper()
		w := call("POST", "/oauth/token", form.Encode(), "application/x-www-form-urlencoded", "")
		if w.Code != want {
			t.Fatalf("exchange: got %d want %d", w.Code, want)
		}
		var v tokens
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Access == "" || v.Refresh == "" || v.Expires != 3600 {
				t.Fatal("missing token or unexpected expiry")
			}
		}
		return v
	}
	code := authorize(false)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "resource": {resource}, "redirect_uri": {callback}, "code": {code}, "code_verifier": {verifier}}
	form.Set("resource", "https://other.example/mcp")
	exchange(form, 400)
	form.Set("resource", resource)
	form.Set("code_verifier", strings.Repeat("z", 43))
	exchange(form, 400)
	form.Set("code_verifier", verifier)
	ro := exchange(form, 200)
	if ro.Scope != "tasks:read" {
		t.Fatal("read-only grant has unexpected scope")
	}
	exchange(form, 400)

	// Attach the real SDK client through the authenticated Streamable HTTP path.
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		hc := &http.Client{Transport: bearerTransport{token: token, base: testHTTPClient(t).Transport}}
		cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		sess, err := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: hc}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return sess
	}
	roSession := connect(ro.Access)
	result, err := roSession.ListTools(ctx, nil)
	if err != nil || len(result.Tools) != 18 {
		t.Fatalf("scoped catalog: %v", err)
	}
	invoke := func(s *mcp.ClientSession, name string, args map[string]any, fail bool) string {
		t.Helper()
		v, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || v == nil || v.IsError != fail {
			t.Fatalf("tool %s failed unexpectedly: %+v %v", name, v, err)
		}
		b, _ := json.Marshal(v.Content)
		return string(b)
	}
	if got := invoke(roSession, "list_tasks", nil, false); !strings.Contains(got, "OWNER example") || strings.Contains(got, "SECRET example") {
		t.Fatal("task list was not grant-scoped")
	}
	// A remote client cannot use the server's paths, only the repository URL,
	// which comes from the RepoReader and not from the server's disk.
	if got := invoke(roSession, "list_projects", nil, false); !strings.Contains(got, "repo_url") || !strings.Contains(got, "https://github.com/runner/r") ||
		strings.Contains(got, "repo_path") || strings.Contains(got, repoDir) || strings.Contains(got, "SECRET") {
		t.Fatalf("scoped projects = %s", got)
	}
	for _, tool := range result.Tools {
		if tool.Name == "list_projects" && !strings.Contains(tool.Description, "repo_url") {
			t.Errorf("list_projects description lacks repo_url: %q", tool.Description)
		}
	}
	if got := invoke(roSession, "get_usage_docs", nil, false); !strings.Contains(got, "repo_url") {
		t.Errorf("scoped usage docs lack repo_url: %s", got)
	}
	invoke(roSession, "get_task", map[string]any{"id": "SECRET-1"}, true)
	invoke(roSession, "list_milestones", map[string]any{"project": "SECRET"}, true)
	invoke(roSession, "record_branch", map[string]any{"id": "OWNER-1", "branch": "blocked"}, true)
	invoke(roSession, "list_statuses", map[string]any{"project": "OWNER"}, false)
	invoke(roSession, "create_task", map[string]any{"project": "OWNER", "title": "unapproved"}, true)

	form.Set("code", authorize(true))
	rw := exchange(form, 200)
	rwSession := connect(rw.Access)
	invoke(rwSession, "create_task", map[string]any{"project": "SECRET", "title": "blocked"}, true)
	if got := invoke(rwSession, "create_task", map[string]any{"project": "OWNER", "title": "approved"}, false); !strings.Contains(got, "OWNER-2") {
		t.Fatal("task was not created")
	}
	invoke(rwSession, "update_task", map[string]any{"id": "OWNER-2", "body": "progress"}, false)
	invoke(rwSession, "add_comment", map[string]any{"id": "OWNER-2", "body": "verified"}, false)
	invoke(rwSession, "link_tasks", map[string]any{"a": "OWNER-1", "b": "SECRET-1", "kind": "related"}, true)
	invoke(rwSession, "link_tasks", map[string]any{"a": "OWNER-1", "b": "OWNER-2", "kind": "related"}, false)
	invoke(rwSession, "unlink_tasks", map[string]any{"a": "OWNER-1", "b": "OWNER-2", "kind": "related"}, false)
	invoke(rwSession, "link_pull_request", map[string]any{"id": "OWNER-2", "url": "https://github.com/example/repo/pull/1"}, false)
	invoke(rwSession, "record_branch", map[string]any{"id": "OWNER-2", "branch": "work"}, false)
	invoke(rwSession, "move_task", map[string]any{"id": "OWNER-2", "before": "OWNER-1"}, false)
	invoke(rwSession, "search_tasks", map[string]any{"query": "verified"}, false)
	if got := invoke(rwSession, "get_task", map[string]any{"id": "OWNER-2"}, false); !strings.Contains(got, "progress") || !strings.Contains(got, "verified") {
		t.Fatal("write results not visible")
	}
	if w := call("GET", "/api/v1/projects", "", "", rw.Access); w.Code != 401 {
		t.Fatal("OAuth token was accepted by the legacy API")
	}
	if w := call("GET", "/api/v1/projects", "", "", owner); w.Code != 200 {
		t.Fatal("owner authentication regressed")
	}

	form.Set("code", authorize(false))
	revocable := exchange(form, 200)
	revoke := url.Values{"client_id": {otherID}, "token": {revocable.Refresh}, "token_type_hint": {"refresh_token"}}
	if w := call("POST", "/oauth/revoke", revoke.Encode(), "application/x-www-form-urlencoded", ""); w.Code != 200 {
		t.Fatalf("revocation response = %d", w.Code)
	}
	connect(revocable.Access)
	revoke.Set("client_id", clientID)
	if w := call("POST", "/oauth/revoke", revoke.Encode(), "application/x-www-form-urlencoded", ""); w.Code != 200 {
		t.Fatalf("revocation response = %d", w.Code)
	}
	if w := call("GET", "/mcp", "", "", revocable.Access); w.Code != 401 {
		t.Fatalf("revoked grant accepted: %d", w.Code)
	}

	// Expiration and administrative revocation are checked on subsequent
	// MCP requests, not just at session initialization.
	form.Set("code", authorize(false))
	temporary := exchange(form, 200)
	grants := call("GET", "/oauth/grants", "", "", owner)
	var approved []store.OAuthGrant
	if grants.Code != 200 || json.Unmarshal(grants.Body.Bytes(), &approved) != nil || len(approved) != 3 {
		t.Fatal("expected three owner-visible grants")
	}
	var expirable string
	sum := sha256.Sum256([]byte(temporary.Access))
	if err := st.DB().QueryRow("SELECT grant_id FROM mcp_oauth_tokens WHERE access_digest = ?", sum[:]).Scan(&expirable); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec("UPDATE mcp_oauth_grants SET expires_at = 1 WHERE id = ?", expirable); err != nil {
		t.Fatal(err)
	}
	if w := call("GET", "/mcp", "", "", temporary.Access); w.Code != 401 {
		t.Fatalf("expired grant accepted: %d", w.Code)
	}
	if w := call("DELETE", "/oauth/grants/"+expirable, "", "", ro.Access); w.Code != 401 {
		t.Fatal("scoped token could revoke a grant")
	}
	if w := call("DELETE", "/oauth/grants/"+expirable, "", "", owner); w.Code != 204 {
		t.Fatal("owner could not revoke an OAuth grant")
	}

	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {otherID}, "resource": {resource}, "refresh_token": {rw.Refresh}}
	exchange(refresh, 400)
	refresh.Set("client_id", clientID)
	fresh := exchange(refresh, 200)
	if fresh.Refresh == rw.Refresh {
		t.Fatal("refresh token was not rotated")
	}
	if w := call("GET", "/mcp", "", "", rw.Access); w.Code != 401 {
		t.Fatalf("old access still accepted: %d", w.Code)
	}
	exchange(refresh, 400)
	if w := call("GET", "/mcp", "", "", fresh.Access); w.Code != 401 {
		t.Fatalf("replayed grant still accepted: %d", w.Code)
	}
}

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}
