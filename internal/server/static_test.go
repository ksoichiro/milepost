package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ksoichiro/milepost/internal/server"
)

const indexBody = "<!doctype html><html><head><title>milepost</title></head></html>"

func staticServer(t *testing.T, opts ...func(*server.Options)) *httptest.Server {
	return staticServerWith(t, indexBody, opts...)
}

func staticServerWith(t *testing.T, index string, opts ...func(*server.Options)) *httptest.Server {
	t.Helper()
	files := fstest.MapFS{
		"index.html":           {Data: []byte(index)},
		"sw.js":                {Data: []byte("// sw")},
		"push-sw.js":           {Data: []byte("// push")},
		"manifest.webmanifest": {Data: []byte("{}")},
		"assets/app-abc123.js": {Data: []byte("console.log(1)")},
	}
	ts, _ := newTestServer(t, append([]func(*server.Options){func(o *server.Options) { o.Static = files }}, opts...)...)
	return ts
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := testHTTPClient(t).Get(url)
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

// staticBases runs a test at the root and under a prefix. prefix is what the
// client puts in front of every path.
var staticBases = []struct {
	name   string
	base   string
	prefix string
}{
	{"root", "", ""},
	{"prefixed", "/pv/", "/pv"},
}

func eachBase(t *testing.T, f func(t *testing.T, ts *httptest.Server, prefix string)) {
	t.Helper()
	for _, b := range staticBases {
		t.Run(b.name, func(t *testing.T) {
			ts := staticServer(t, func(o *server.Options) { o.BasePath = b.base })
			f(t, ts, b.prefix)
		})
	}
}

func TestStaticServesIndexForAppRoutes(t *testing.T) {
	t.Parallel()
	eachBase(t, func(t *testing.T, ts *httptest.Server, prefix string) {
		resp, body := get(t, ts.URL+prefix+"/p/MOD/tasks/MOD-1")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "<title>milepost</title>") {
			t.Fatalf("status=%d body=%q", resp.StatusCode, body)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("fallback Cache-Control = %q", got)
		}
	})
}

func TestStaticServesAssetWithImmutableCache(t *testing.T) {
	t.Parallel()
	eachBase(t, func(t *testing.T, ts *httptest.Server, prefix string) {
		resp, body := get(t, ts.URL+prefix+"/assets/app-abc123.js")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "console.log") {
			t.Fatalf("status=%d body=%q", resp.StatusCode, body)
		}
		if got := resp.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Fatalf("Cache-Control = %q", got)
		}
	})
}

func TestStaticManifestContentType(t *testing.T) {
	t.Parallel()
	eachBase(t, func(t *testing.T, ts *httptest.Server, prefix string) {
		resp, _ := get(t, ts.URL+prefix+"/manifest.webmanifest")
		if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/manifest+json") {
			t.Fatalf("Content-Type = %q", got)
		}
	})
}

func TestStaticIndexAndSWAreNoCache(t *testing.T) {
	t.Parallel()
	eachBase(t, func(t *testing.T, ts *httptest.Server, prefix string) {
		for _, p := range []string{"/", "/sw.js", "/push-sw.js", "/manifest.webmanifest"} {
			resp, _ := get(t, ts.URL+prefix+p)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s: status %d", p, resp.StatusCode)
			}
			if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
				t.Fatalf("%s: Cache-Control = %q", p, got)
			}
		}
	})
}

func TestStaticNeverShadowsAPI404(t *testing.T) {
	t.Parallel()
	eachBase(t, func(t *testing.T, ts *httptest.Server, prefix string) {
		resp, _ := get(t, ts.URL+prefix+"/api/v1/nope")
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Type"); got != "application/problem+json" {
			t.Fatalf("Content-Type = %q", got)
		}
	})
}

// A missing file must not be answered with index.html: a stale page of an
// older build importing a hashed chunk would get HTML with a 200 and fail to
// parse it, instead of a 404 it can recover from by reloading.
func TestStaticMissingAssetIs404(t *testing.T) {
	t.Parallel()
	eachBase(t, func(t *testing.T, ts *httptest.Server, prefix string) {
		for _, p := range []string{"/assets/app-old999.js", "/assets/nested/gone.css", "/icons/missing.png", "/favicon.ico"} {
			resp, body := get(t, ts.URL+prefix+p)
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("%s: status = %d body=%q", p, resp.StatusCode, body)
			}
			if got := resp.Header.Get("Content-Type"); got != "application/problem+json" {
				t.Fatalf("%s: Content-Type = %q", p, got)
			}
		}
	})
}

func TestIndexInjectsRootBase(t *testing.T) {
	t.Parallel()
	ts := staticServer(t, func(o *server.Options) { o.Version = "" })
	resp, body := get(t, ts.URL+"/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, want := range []string{`<base href="/">`, `<meta name="milepost-base" content="/">`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %q", want, body)
		}
	}
	for _, unwanted := range []string{"milepost-instance", "milepost-version"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("unexpected %s: %q", unwanted, body)
		}
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestIndexInjectsBaseAndLabel(t *testing.T) {
	t.Parallel()
	ts := staticServer(t, func(o *server.Options) {
		o.BasePath = "/pv/"
		o.InstanceLabel = "a<b"
		o.Version = "5d3ae9e-dirty"
	})
	const injected = `<head><base href="/pv/"><meta name="milepost-base" content="/pv/"><meta name="milepost-instance" content="a&lt;b"><meta name="milepost-version" content="5d3ae9e-dirty">`
	for _, p := range []string{"/pv/", "/pv/index.html", "/pv/p/MOD/tasks/MOD-1"} {
		resp, body := get(t, ts.URL+p)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d", p, resp.StatusCode)
		}
		if !strings.Contains(body, injected) {
			t.Errorf("%s: body lacks injection right after <head>: %q", p, body)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control = %q", p, got)
		}
	}
}

func TestIndexWithoutHead(t *testing.T) {
	t.Parallel()
	ts := staticServerWith(t, "<!doctype html><title>milepost</title>", func(o *server.Options) { o.Version = "" })
	_, body := get(t, ts.URL+"/")
	const want = `<base href="/"><meta name="milepost-base" content="/"><!doctype html><title>milepost</title>`
	if body != want {
		t.Fatalf("body = %q", body)
	}
}
