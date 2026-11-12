package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

// probeServer answers the initialize and the rate limit read like app-server.
func probeServer(t *testing.T, readReply string) (io.Writer, io.Reader) {
	t.Helper()
	cr, cw := io.Pipe() // client -> server
	sr, sw := io.Pipe() // server -> client
	go func() {
		defer func() { _ = sw.Close() }()
		sc := bufio.NewScanner(cr)
		for sc.Scan() {
			var m rpcMsg
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			switch m.Method {
			case "initialize":
				_, _ = io.WriteString(sw, `{"id":1,"result":{}}`+"\n")
			case kindRateLimit:
				_, _ = io.WriteString(sw, readReply+"\n")
				return
			}
		}
	}()
	return cw, sr
}

func TestReadRateLimitsFromFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/rate_limits_read.json")
	if err != nil {
		t.Fatal(err)
	}
	reply := strings.Replace(strings.TrimSpace(string(raw)), `"id":"rl-1"`, `"id":2`, 1)
	w, r := probeServer(t, reply)
	got, err := readRateLimits(context.Background(), w, r)
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Status  string                    `json:"status"`
		Windows map[string]map[string]any `json:"unifiedWindows"`
	}
	if err := json.Unmarshal(got, &info); err != nil {
		t.Fatal(err)
	}
	if info.Status != "allowed" || info.Windows["five_hour"]["utilization"] != 0.19 || info.Windows["seven_day"]["utilization"] != 0.04 {
		t.Fatalf("unexpected info: %s", got)
	}
}

func TestReadRateLimitsError(t *testing.T) {
	w, r := probeServer(t, `{"id":2,"error":{"code":-32000,"message":"not signed in"}}`)
	if _, err := readRateLimits(context.Background(), w, r); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadRateLimitsNoWindows(t *testing.T) {
	w, r := probeServer(t, `{"id":2,"result":{"rateLimits":{"primary":null,"secondary":null}}}`)
	if _, err := readRateLimits(context.Background(), w, r); err == nil {
		t.Fatal("want an error when no window is known")
	}
}
