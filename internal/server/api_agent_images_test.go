package server_test

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/server"
)

var testPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func (e *agentAPIEnv) raw(t *testing.T, method, path, token, contentType string, body []byte) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, e.url+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestUploadImage(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	path := "/api/v1/agent-sessions/" + a.ID + "/images"

	// The declared content type does not matter, the bytes decide.
	for _, ct := range []string{"image/png", "application/octet-stream", "text/plain", ""} {
		resp, body := e.raw(t, http.MethodPost, path, agentToken, ct, testPNG)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"media_type":"image/png"`) ||
			!strings.Contains(string(body), `"size":16`) {
			t.Errorf("content type %q: %d %s", ct, resp.StatusCode, body)
		}
	}
	if resp, _ := e.raw(t, http.MethodPost, path, agentToken, "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("svg = %d, want 422", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodPost, path, agentToken, "image/png", nil); resp.StatusCode != http.StatusBadRequest {
		// Huma refuses a missing RawBody before the handler runs, so an empty
		// upload is a 400 rather than the 422 of a non-image.
		t.Errorf("empty body = %d, want 400", resp.StatusCode)
	}
	big := append(append([]byte{}, testPNG...), make([]byte, 4<<20)...)
	if resp, _ := e.raw(t, http.MethodPost, path, agentToken, "image/png", big); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("over 4 MiB = %d, want 413", resp.StatusCode)
	}
	tooLarge := append(append([]byte{}, testPNG...), make([]byte, 3800000)...)
	if resp, _ := e.raw(t, http.MethodPost, path, agentToken, "image/png", tooLarge); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("over 3.5 MB = %d, want 422", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodPost, "/api/v1/agent-sessions/nope/images", agentToken, "image/png", testPNG); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodPost, path, "", "image/png", testPNG); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no bearer = %d, want 401", resp.StatusCode)
	}
	// A server without a token keeps agent endpoints off (design: they run commands).
	open := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	if resp, _ := open.raw(t, http.MethodPost, path, "", "image/png", testPNG); resp.StatusCode != http.StatusForbidden {
		t.Errorf("server without token = %d, want 403", resp.StatusCode)
	}
}

func TestGetImage(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	base := "/api/v1/agent-sessions/" + a.ID + "/images"
	_, body := e.raw(t, http.MethodPost, base, agentToken, "image/png", testPNG)
	id := string(body[strings.Index(string(body), `"id":"`)+6:][:68])

	resp, got := e.raw(t, http.MethodGet, base+"/"+id, agentToken, "", nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, testPNG) {
		t.Fatalf("get = %d %q", resp.StatusCode, got)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if resp, _ := e.raw(t, http.MethodGet, base+"/"+strings.Repeat("0", 64)+".png", agentToken, "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing = %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodGet, base+"/..%2Fx", agentToken, "", nil); resp.StatusCode != http.StatusUnprocessableEntity && resp.StatusCode != http.StatusNotFound {
		t.Errorf("bad id = %d", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodGet, base+"/"+id, "", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no bearer = %d, want 401", resp.StatusCode)
	}
	open := newAgentAPI(t, func(o *server.Options) { o.Token = "" })
	if resp, _ := open.raw(t, http.MethodGet, base+"/"+id, "", "", nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("server without token = %d, want 403", resp.StatusCode)
	}
}

func TestMessageWithImageIDs(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueue(t, nil, q)
	a := e.liveSession(t)
	base := "/api/v1/agent-sessions/" + a.ID
	_, body := e.raw(t, http.MethodPost, base+"/images", agentToken, "image/png", testPNG)
	id := string(body[strings.Index(string(body), `"id":"`)+6:][:68])

	// Play the host: take the command and acknowledge it.
	go func() {
		cmds := q.Poll(t.Context(), a.ID, 5*time.Second)
		for _, c := range cmds {
			q.Ack(a.ID, c.ID)
		}
	}()
	status, _ := e.do(t, http.MethodPost, base+"/messages", agentToken, map[string]any{"image_ids": []string{id}})
	if status != http.StatusNoContent {
		t.Errorf("image-only message = %d, want 204", status)
	}
	status, _ = e.do(t, http.MethodPost, base+"/messages", agentToken, map[string]any{"text": "x", "image_ids": []string{"../x"}})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("bad id = %d, want 422", status)
	}
	status, _ = e.do(t, http.MethodPost, base+"/messages", agentToken, map[string]any{})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("empty message = %d, want 422", status)
	}
}

func TestClientImageRoundTrip(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	c := client.New(e.url, "tester", agentToken).WithHTTPClient(testHTTPClient(t))
	info, err := c.UploadAgentImage(t.Context(), a.ID, testPNG)
	if err != nil {
		t.Fatal(err)
	}
	if info.MediaType != "image/png" || info.Size != len(testPNG) {
		t.Errorf("info = %+v", info)
	}
	data, mt, err := c.FetchAgentImage(t.Context(), a.ID, info.ID)
	if err != nil || mt != "image/png" || !bytes.Equal(data, testPNG) {
		t.Errorf("fetch = %q %q %v", data, mt, err)
	}
}

// A host that could not fetch an image fails the command, and the owner gets
// that reason instead of "not reachable".
func TestMessageFailedByHostReturnsReason(t *testing.T) {
	t.Parallel()
	q := agent.NewQueue()
	e := newAgentAPIQueue(t, nil, q)
	a := e.liveSession(t)
	base := "/api/v1/agent-sessions/" + a.ID
	_, body := e.raw(t, http.MethodPost, base+"/images", agentToken, "image/png", testPNG)
	id := string(body[strings.Index(string(body), `"id":"`)+6:][:68])

	go func() {
		for _, c := range q.Poll(t.Context(), a.ID, 5*time.Second) {
			q.Fail(a.ID, c.ID, "could not fetch image "+id)
		}
	}()
	status, resp := e.do(t, http.MethodPost, base+"/messages", agentToken, map[string]any{"image_ids": []string{id}})
	if detail, _ := resp["detail"].(string); status != http.StatusBadGateway || !strings.Contains(detail, "could not fetch image") {
		t.Errorf("failed message = %d %v, want 502 with the reason", status, resp)
	}
}

func TestUploadPendingImage(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	path := "/api/v1/projects/MOD/chat-images"

	resp, body := e.raw(t, http.MethodPost, path, agentToken, "image/png", testPNG)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"media_type":"image/png"`) {
		t.Fatalf("upload = %d %s", resp.StatusCode, body)
	}
	if resp, _ := e.raw(t, http.MethodPost, path, agentToken, "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("svg = %d, want 422", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodPost, "/api/v1/projects/NOPE/chat-images", agentToken, "image/png", testPNG); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown project = %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.raw(t, http.MethodPost, path, "", "image/png", testPNG); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no bearer = %d, want 401", resp.StatusCode)
	}
}

func TestStartChatWithUnknownImageIs422(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	req := `{"prompt":"hi","image_ids":["` + strings.Repeat("a", 64) + `.png"]}`
	resp, body := e.raw(t, http.MethodPost, "/api/v1/projects/MOD/chats", agentToken, "application/json", []byte(req))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("start chat = %d %s, want 422", resp.StatusCode, body)
	}
}
