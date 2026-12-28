package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// newTestServer starts the real server on a temp-file store and returns it
// with a client pointed at it. A token set via opts is also given to the client.
func newTestServer(t *testing.T, opts ...func(*server.Options)) (*httptest.Server, *client.Client) {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	o := server.Options{Version: "test"}
	for _, f := range opts {
		f(&o)
	}
	ts := httptest.NewServer(server.New(st, o))
	t.Cleanup(ts.Close)
	return ts, client.New(ts.URL, "tester", o.Token).WithHTTPClient(testHTTPClient(t))
}

func TestHealth(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	h, err := c.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.Status != "ok" || h.Version != "test" {
		t.Errorf("health = %+v", h)
	}
}

func TestTokenRequiredWhenConfigured(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, func(o *server.Options) { o.Token = "secret" })

	if _, err := client.New(ts.URL, "", "").WithHTTPClient(testHTTPClient(t)).ListProjects(context.Background(), false); err == nil {
		t.Fatal("expected 401")
	} else {
		var ae *client.APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusUnauthorized {
			t.Errorf("err = %v", err)
		}
	}
	if _, err := c.ListProjects(context.Background(), false); err != nil {
		t.Errorf("with token: %v", err)
	}
	if _, err := client.New(ts.URL, "", "").WithHTTPClient(testHTTPClient(t)).Health(context.Background()); err != nil {
		t.Errorf("health must be exempt: %v", err)
	}
}

func TestOpenAPIServed(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Paths["/api/v1/projects"]; !ok {
		t.Errorf("paths = %v", doc.Paths)
	}
}

func TestRootWithoutStatic(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	resp, err := testHTTPClient(t).Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

func TestHTTPMCPEndpointServesInitialize(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

// postInitializeWithHost sends an MCP initialize request with the given Host
// header, as a reverse proxy such as Tailscale Serve would forward it.
func postInitializeWithHost(t *testing.T, ts *httptest.Server, host string) int {
	t.Helper()
	return postInitializeAt(t, ts, host, "/mcp")
}

func postInitializeAt(t *testing.T, ts *httptest.Server, host, path string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestHTTPMCPRejectsNonLoopbackHostByDefault(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	if got := postInitializeWithHost(t, ts, "fuda.example.ts.net"); got != http.StatusForbidden {
		t.Errorf("status = %d, want 403", got)
	}
}

func TestHTTPMCPAllowsNonLoopbackHostWhenRemoteEnabled(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, func(o *server.Options) { o.MCPAllowRemote = true })
	if got := postInitializeWithHost(t, ts, "fuda.example.ts.net"); got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
}

func TestHTTPMCPEndpointRequiresToken(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, func(o *server.Options) { o.Token = "secret" })
	resp, err := testHTTPClient(t).Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

type headerTransport struct {
	headers map[string]string
	base    http.RoundTripper
}

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.headers {
		r.Header.Set(k, v)
	}
	return h.base.RoundTrip(r)
}

func TestHTTPMCPSessionUsesActorHeaderAndToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ts, c := newTestServer(t, func(o *server.Options) { o.Token = "secret" })
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "T"}); err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Transport: headerTransport{headers: map[string]string{"Authorization": "Bearer secret", "X-Milepost-Actor": "http-agent"}, base: testHTTPClient(t).Transport}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "add_comment", Arguments: map[string]any{"id": "MOD-1", "body": "hi"}})
	if err != nil || res.IsError {
		t.Fatalf("add_comment: %v %v", err, res.Content[0].(*mcp.TextContent).Text)
	}
	cms, err := c.ListComments(ctx, "MOD-1")
	if err != nil || len(cms) != 1 || cms[0].Actor != "http-agent" {
		t.Errorf("comments = %+v, err %v", cms, err)
	}
}
