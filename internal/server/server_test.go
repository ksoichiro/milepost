package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
)

// newTestServer starts the real server on a temp-file store and returns it
// with a client pointed at it. A token set via opts is also given to the client.
func newTestServer(t *testing.T, opts ...func(*server.Options)) (*httptest.Server, *client.Client) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	o := server.Options{Version: "test"}
	for _, f := range opts {
		f(&o)
	}
	ts := httptest.NewServer(server.New(st, o))
	t.Cleanup(ts.Close)
	return ts, client.New(ts.URL, "tester", o.Token)
}

func TestHealth(t *testing.T) {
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
	ts, c := newTestServer(t, func(o *server.Options) { o.Token = "secret" })

	if _, err := client.New(ts.URL, "", "").ListProjects(context.Background(), false); err == nil {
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
	if _, err := client.New(ts.URL, "", "").Health(context.Background()); err != nil {
		t.Errorf("health must be exempt: %v", err)
	}
}

func TestOpenAPIServed(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/api/openapi.json")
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
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
}
