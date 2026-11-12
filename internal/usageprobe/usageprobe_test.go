package usageprobe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeClaude(t *testing.T, script string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	return p
}

func TestProbeClaudeReadsRateLimitEvent(t *testing.T) {
	p := fakeClaude(t, `cat >/dev/null
echo '{"type":"system","subtype":"init"}'
echo '{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.1,"resetsAt":1793422800,"status":"allowed"}}}}'
sleep 30`)
	got, err := ProbeClaude(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"five_hour"`) {
		t.Fatalf("got %s", got)
	}
}

func TestProbeClaudeNoEvent(t *testing.T) {
	p := fakeClaude(t, `cat >/dev/null
echo '{"type":"result","is_error":true,"result":"Not logged in"}'`)
	if _, err := ProbeClaude(context.Background(), p); err == nil || !strings.Contains(err.Error(), "no usage") {
		t.Fatalf("err = %v", err)
	}
}

func TestProbeUnavailable(t *testing.T) {
	_, err := Prober{Path: func(string) string { return "" }}.Probe(context.Background(), "codex")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}
