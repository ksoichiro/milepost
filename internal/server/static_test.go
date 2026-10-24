package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ksoichiro/fuda/internal/server"
)

const indexBody = "<!doctype html><title>fuda</title>"

func staticServer(t *testing.T) *httptest.Server {
	t.Helper()
	files := fstest.MapFS{
		"index.html":           {Data: []byte(indexBody)},
		"sw.js":                {Data: []byte("// sw")},
		"manifest.webmanifest": {Data: []byte("{}")},
		"assets/app-abc123.js": {Data: []byte("console.log(1)")},
	}
	ts, _ := newTestServer(t, func(o *server.Options) { o.Static = files })
	return ts
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestStaticServesIndexForAppRoutes(t *testing.T) {
	ts := staticServer(t)
	resp, body := get(t, ts.URL+"/p/MOD/tasks/MOD-1")
	if resp.StatusCode != http.StatusOK || body != indexBody {
		t.Fatalf("status=%d body=%q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("fallback Cache-Control = %q", got)
	}
}

func TestStaticServesAssetWithImmutableCache(t *testing.T) {
	ts := staticServer(t)
	resp, body := get(t, ts.URL+"/assets/app-abc123.js")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "console.log") {
		t.Fatalf("status=%d body=%q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestStaticManifestContentType(t *testing.T) {
	ts := staticServer(t)
	resp, _ := get(t, ts.URL+"/manifest.webmanifest")
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/manifest+json") {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestStaticIndexAndSWAreNoCache(t *testing.T) {
	ts := staticServer(t)
	for _, p := range []string{"/", "/sw.js", "/manifest.webmanifest"} {
		resp, _ := get(t, ts.URL+p)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", p, resp.StatusCode)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s: Cache-Control = %q", p, got)
		}
	}
}

func TestStaticNeverShadowsAPI404(t *testing.T) {
	ts := staticServer(t)
	resp, _ := get(t, ts.URL+"/api/v1/nope")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q", got)
	}
}

// A missing file must not be answered with index.html: a stale page of an
// older build importing a hashed chunk would get HTML with a 200 and fail to
// parse it, instead of a 404 it can recover from by reloading.
func TestStaticMissingAssetIs404(t *testing.T) {
	ts := staticServer(t)
	for _, p := range []string{"/assets/app-old999.js", "/assets/nested/gone.css", "/icons/missing.png", "/favicon.ico"} {
		resp, body := get(t, ts.URL+p)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d body=%q", p, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Content-Type"); got != "application/problem+json" {
			t.Fatalf("%s: Content-Type = %q", p, got)
		}
	}
}
