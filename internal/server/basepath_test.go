package server_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/server"
)

func withBase(o *server.Options) { o.BasePath = "/pv/" }

func TestBasePathServesAPI(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, withBase)
	resp, err := testHTTPClient(t).Get(ts.URL + "/pv/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	// The client must keep the prefix when it joins API paths.
	c := client.New(ts.URL+"/pv", "tester", "").WithHTTPClient(testHTTPClient(t))
	if _, err := c.Health(context.Background()); err != nil {
		t.Errorf("client Health under prefix: %v", err)
	}
}

func TestBasePathRejectsOutsidePaths(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, withBase)
	for _, p := range []string{"/api/v1/health", "/"} {
		resp, err := testHTTPClient(t).Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("GET %s content type = %q", p, ct)
		}
	}
}

func TestBasePathRedirectsBareBase(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, withBase)
	hc := &http.Client{Transport: testHTTPClient(t).Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Get(ts.URL + "/pv?x=1")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Errorf("status = %d, want 308", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "/pv/?x=1" {
		t.Errorf("Location = %q, want /pv/?x=1", got)
	}
}

func TestBasePathServesMCP(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, withBase)
	if got := postInitializeAt(t, ts, "", "/pv/mcp"); got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
}

func TestBasePathDocsUsePrefix(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t, withBase)
	resp, err := testHTTPClient(t).Get(ts.URL + "/pv/api/docs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "/pv/api/openapi") {
		t.Errorf("docs page does not reference /pv/api/openapi:\n%s", body)
	}
}

func TestRootBaseUnchanged(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
}
