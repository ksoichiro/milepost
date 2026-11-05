package server_test

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// rawClient keeps Go's transport from adding and undoing gzip itself, so the
// tests see the encoding the server chose.
func rawClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DisableCompression: true}}
}

func TestJSONResponsesAreGzipped(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.url+"/api/v1/agent-sessions/"+a.ID+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := rawClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ce := resp.Header.Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", ce)
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.NewDecoder(zr).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["events"]; !ok {
		t.Fatalf("body has no events key: %v", body)
	}
}

func TestStreamIsNotCompressed(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	a := e.liveSession(t)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, e.url+"/api/v1/agent-sessions/"+a.ID+"/stream?after=0", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := rawClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("Content-Encoding = %q, want none", ce)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	// The first frame must arrive while the stream stays open, which only
	// happens when every frame is flushed through the middleware.
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if after, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				got <- after
				return
			}
		}
		got <- ""
	}()
	select {
	case ev := <-got:
		if ev != "session" {
			t.Fatalf("first frame = %q", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame within 5s: stream is buffered")
	}
}
