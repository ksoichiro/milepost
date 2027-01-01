package client_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/ksoichiro/milepost/internal/client"
)

func TestAPIErrorDecoded(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"nope"}`))
	}))
	defer ts.Close()
	_, err := client.New(ts.URL, "", "").GetProject(context.Background(), "X")
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != 404 || ae.Title != "Not Found" || ae.Detail != "nope" {
		t.Fatalf("err = %#v", err)
	}
}

func TestHeaders(t *testing.T) {
	var got http.Header
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","version":"v"}`))
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	if _, err := client.New(ts.URL, "bob", "tok").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Milepost-Actor") != "bob" || got.Get("Authorization") != "Bearer tok" || got.Get("Accept") != "application/json" {
		t.Errorf("headers = %v", got)
	}
	if _, err := client.New(ts.URL, "", "").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["X-Milepost-Actor"]; ok {
		t.Error("actor header must be omitted when empty")
	}
	if _, ok := got["Authorization"]; ok {
		t.Error("authorization must be omitted when no token")
	}
	if _, err := client.NewInProcess(h, "x").Health(context.Background()); err != nil {
		t.Fatalf("in-process: %v", err)
	}
	if got.Get("X-Milepost-Actor") != "x" {
		t.Errorf("in-process actor header missing")
	}
}

func TestAgentImageRequests(t *testing.T) {
	var method, path, ct, auth string
	var body []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, ct, auth = r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		body, _ = io.ReadAll(r.Body)
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNGDATA"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"abc.png","media_type":"image/png","size":3}`))
	}))
	defer ts.Close()
	c := client.New(ts.URL, "a", "tok")

	info, err := c.UploadAgentImage(context.Background(), "s1", []byte("raw"))
	if err != nil || info.ID != "abc.png" || info.MediaType != "image/png" || info.Size != 3 {
		t.Fatalf("upload = %+v, %v", info, err)
	}
	if method != http.MethodPost || path != "/api/v1/agent-sessions/s1/images" || ct != "application/octet-stream" ||
		auth != "Bearer tok" || string(body) != "raw" {
		t.Errorf("upload request = %s %s %q %q %q", method, path, ct, auth, body)
	}

	data, mt, err := c.FetchAgentImage(context.Background(), "s1", "abc.png")
	if err != nil || string(data) != "PNGDATA" || mt != "image/png" {
		t.Fatalf("fetch = %q %q %v", data, mt, err)
	}
	if method != http.MethodGet || path != "/api/v1/agent-sessions/s1/images/abc.png" {
		t.Errorf("fetch request = %s %s", method, path)
	}
}

func TestRestartAgentSession(t *testing.T) {
	var method, path, body string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.EscapedPath(), string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()
	c := client.New(ts.URL, "bob", "tok")
	if err := c.RestartAgentSession(context.Background(), "S/1", true); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPost || path != "/api/v1/agent-sessions/S%2F1/restart" || body != `{"after_turn":true}` {
		t.Errorf("request = %s %s %s", method, path, body)
	}
}

func TestAgentHeader(t *testing.T) {
	var got http.Header
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","version":"v"}`))
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	if _, err := client.New(ts.URL, "bob", "").WithAgent("s1").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Milepost-Agent") != "s1" {
		t.Errorf("do: headers = %v", got)
	}
	// The reply is not an image, so the call may fail. Only the request matters.
	_, _, _ = client.New(ts.URL, "bob", "").WithAgent("s2").FetchAgentImage(context.Background(), "s", "i")
	if got.Get("X-Milepost-Agent") != "s2" {
		t.Errorf("doRaw: headers = %v", got)
	}
	if _, err := client.New(ts.URL, "bob", "").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["X-Milepost-Agent"]; ok {
		t.Error("agent header must be omitted when empty")
	}
}

func TestListProjectBranchesFollowsCursors(t *testing.T) {
	var cursors []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("cursor")
		cursors = append(cursors, c)
		w.Header().Set("Content-Type", "application/json")
		switch c {
		case "":
			_, _ = w.Write([]byte(`{"repo_path":"/r","branches":[{"name":"a"}],"next_cursor":"c1"}`))
		default:
			_, _ = w.Write([]byte(`{"repo_path":"/r","branches":[{"name":"b"}],"next_cursor":"","error":"note"}`))
		}
	}))
	defer ts.Close()

	got, err := client.New(ts.URL, "", "").ListProjectBranches(context.Background(), "MOD")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Branches) != 2 || got.Branches[0].Name != "a" || got.Branches[1].Name != "b" || got.Error != "note" || got.NextCursor != "" {
		t.Fatalf("got %+v", got)
	}
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "c1" {
		t.Fatalf("cursors = %v", cursors)
	}
}

func TestExportToCopiesTheBytes(t *testing.T) {
	doc := "{\n  \"version\": 3\n}\n"
	cut := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/data/export" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, doc)
		if cut {
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
	}))
	defer ts.Close()
	c := client.New(ts.URL, "me", "")
	var got strings.Builder
	if err := c.ExportTo(context.Background(), &got); err != nil || got.String() != doc {
		t.Errorf("got %q, %v", got.String(), err)
	}
	cut = true
	if err := c.ExportTo(context.Background(), io.Discard); err == nil {
		t.Error("a response that breaks off gave no error")
	}
}

func TestImportFromStreamsTheBody(t *testing.T) {
	var got string
	status := http.StatusNoContent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/data/import" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %s", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(status)
	}))
	defer ts.Close()
	c := client.New(ts.URL, "me", "")
	if err := c.ImportFrom(context.Background(), strings.NewReader(`{"version":3}`)); err != nil || got != `{"version":3}` {
		t.Errorf("got %q, %v", got, err)
	}
	status = http.StatusConflict
	var apiErr *client.APIError
	if err := c.ImportFrom(context.Background(), strings.NewReader(`{}`)); !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict {
		t.Errorf("err = %v, want a 409", err)
	}
	// An error of the reader must not look like the end of the document.
	broken := errors.New("broken")
	if err := c.ImportFrom(context.Background(), io.MultiReader(strings.NewReader(`{`), iotest.ErrReader(broken))); !errors.Is(err, broken) {
		t.Errorf("err = %v, want the reader's", err)
	}
}
