package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func TestBinariesEndpoints(t *testing.T) {
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	found := map[string]string{"claude": "/bin/claude"}
	det := binaries.New(func(name string) (string, error) {
		if p, ok := found[name]; ok {
			return p, nil
		}
		return "", errors.New(name + " not found")
	}, func(context.Context, string) (string, error) { return "1.0.0", nil })
	det.Detect(context.Background())
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Binaries: det}))
	t.Cleanup(ts.Close)

	code, body := pushDo(t, http.MethodGet, ts.URL+"/api/v1/binaries", "")
	if code != http.StatusOK || !strings.Contains(body, `"path":"/bin/claude"`) || !strings.Contains(body, `"version":"1.0.0"`) ||
		!strings.Contains(body, `"reason":"codex not found"`) {
		t.Fatalf("GET = %d %s", code, body)
	}

	found["codex"] = "/bin/codex"
	code, body = pushDo(t, http.MethodPost, ts.URL+"/api/v1/binaries/detect", "")
	if code != http.StatusOK || !strings.Contains(body, `"path":"/bin/codex"`) || strings.Contains(body, "not found") {
		t.Fatalf("POST detect = %d %s", code, body)
	}
	_, body = pushDo(t, http.MethodGet, ts.URL+"/api/v1/binaries", "")
	if !strings.Contains(body, `"path":"/bin/codex"`) {
		t.Errorf("GET after detect = %s, want the new result", body)
	}
}

func TestBinariesEndpointsWithoutDetector(t *testing.T) {
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test"}))
	t.Cleanup(ts.Close)
	if code, _ := pushDo(t, http.MethodGet, ts.URL+"/api/v1/binaries", ""); code != http.StatusServiceUnavailable {
		t.Errorf("GET = %d, want 503", code)
	}
}
