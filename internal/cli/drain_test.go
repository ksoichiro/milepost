package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// startDrained serves h on a free port. stop ends it as the server command does
// and returns how long that took.
func startDrained(t *testing.T, h http.HandlerFunc) (addr string, d *drainer, stop func(limit time.Duration) time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	d = newDrainer(&http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }})
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.srv.Serve(l) }()
	return l.Addr().String(), d, func(limit time.Duration) time.Duration {
		t.Helper()
		cancel()
		start := time.Now()
		if err := d.shutdown(limit); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		took := time.Since(start)
		if err := waitErr(t, done); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
		return took
	}
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&b, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &b
}

// A proxy or a browser can open a connection and send nothing on it.
// http.Server.Shutdown alone waits 5 seconds for such a connection.
func TestShutdownDoesNotWaitForAnUnusedConnection(t *testing.T) {
	addr, d, stop := startDrained(t, func(http.ResponseWriter, *http.Request) {})
	c := dial(t, addr)
	waitFor(t, "connection", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.unused) == 1 })
	if took := stop(30 * time.Second); took > 3*time.Second {
		t.Errorf("shutdown took %v", took)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Errorf("the connection is still open: %v", err)
	}
}

func TestShutdownLetsARequestFinish(t *testing.T) {
	entered := make(chan struct{})
	addr, _, stop := startDrained(t, func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		time.Sleep(100 * time.Millisecond)
		_, _ = io.WriteString(w, "finished")
	})
	c := dial(t, addr)
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	<-entered
	stop(30 * time.Second)
	b, err := io.ReadAll(c)
	if err != nil || !strings.HasSuffix(string(b), "finished") {
		t.Errorf("answer = %q, %v", b, err)
	}
}

// A request that never ends must not turn a stop into a failure, and the log
// has to name it.
func TestShutdownCutsOffAndNamesAStuckRequest(t *testing.T) {
	logs := captureLog(t)
	entered := make(chan struct{})
	addr, _, stop := startDrained(t, func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		_, _ = io.ReadAll(r.Body)
	})
	c := dial(t, addr)
	if _, err := io.WriteString(c, "POST /stuck?q=private HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	<-entered
	if took := stop(200 * time.Millisecond); took > 3*time.Second {
		t.Errorf("shutdown took %v", took)
	}
	if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "POST /stuck") || strings.Contains(out, "private") {
		t.Errorf("log = %q", out)
	}
}
