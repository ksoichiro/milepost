package server_test

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/server"
)

// requestLog waits for the log line of a request to path. It captures debug
// lines too, so a request that must not be an error can still be awaited.
func requestLog(t *testing.T, logs *syncBuffer, path string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for line := range strings.Lines(logs.String()) {
			if strings.Contains(line, "msg=request") && strings.Contains(line, "path="+path+" ") {
				return line
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no request log for %s in:\n%s", path, logs.String())
	return ""
}

func captureDebugLogs(t *testing.T) *syncBuffer {
	t.Helper()
	logs := captureLogs(t) // restores the default logger afterwards
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return logs
}

// A runner drops a waiting claim when a slot gets free. When the connection
// closes before the body has arrived, nothing went wrong on the server.
func TestDroppedRequestBodyIsNotLoggedAsError(t *testing.T) {
	logs := captureDebugLogs(t)
	ts, c := newTestServer(t, withServerToken)
	e, err := c.AddRunner(t.Context(), "studio")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := client.NewRunner(ts.URL, "").WithHTTPClient(testHTTPClient(t)).Register(t.Context(), e.Code)
	if err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/runner/claim"
	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{",
		path, ts.Listener.Addr(), reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	// Half-closing ends the body early and still lets the test read the status,
	// which shows that the request got as far as reading the body.
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if !strings.Contains(string(reply), "cannot read request body") {
		t.Fatalf("reply = %s, want the body read to fail", reply)
	}

	if line := requestLog(t, logs, path); !strings.Contains(line, "level=DEBUG") {
		t.Errorf("log = %s, want level DEBUG", line)
	}
}

func TestServerFaultIsLoggedAsError(t *testing.T) {
	logs := captureDebugLogs(t)
	ts, _ := newTestServer(t, func(o *server.Options) { o.BackupDir = "" })
	const path = "/api/v1/data/backup"
	resp, err := testHTTPClient(t).Post(ts.URL+path, "application/json", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	if line := requestLog(t, logs, path); !strings.Contains(line, "level=ERROR") {
		t.Errorf("log = %s, want level ERROR", line)
	}
}
