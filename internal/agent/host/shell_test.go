package host

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
)

func TestRunShell(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	res := runShell(t.Context(), "pwd; echo err >&2; exit 3", dir, os.Environ(), time.Minute)
	if res.ExitCode != 3 {
		t.Errorf("exit code = %d, want 3", res.ExitCode)
	}
	if !strings.Contains(res.Output, "err") || !strings.Contains(res.Output, strings.TrimPrefix(dir, "/private")) {
		t.Errorf("output = %q, want the cwd and stderr", res.Output)
	}
}

func TestRunShellTimeoutKillsTheGroup(t *testing.T) {
	t.Parallel()
	start := time.Now()
	res := runShell(t.Context(), "sleep 30 & sleep 30", t.TempDir(), os.Environ(), 200*time.Millisecond)
	if !res.TimedOut {
		t.Errorf("TimedOut = false: %+v", res)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("took %v, the process group was not killed", time.Since(start))
	}
}

func TestCutOutputKeepsBothEnds(t *testing.T) {
	t.Parallel()
	long := "HEAD" + strings.Repeat("x", 100<<10) + "TAIL"
	got, cut := cutOutput(long)
	if !cut || !strings.HasPrefix(got, "HEAD") || !strings.HasSuffix(got, "TAIL") || len(got) >= len(long) {
		t.Errorf("cutOutput kept %d bytes (cut=%v)", len(got), cut)
	}
	if short, cut := cutOutput("ok"); short != "ok" || cut {
		t.Errorf("short output changed: %q %v", short, cut)
	}
}

func TestShellCommandRejectsBlank(t *testing.T) {
	t.Parallel()
	if _, err := shellCommand(json.RawMessage(`{"command":"  "}`)); err == nil {
		t.Error("blank command accepted")
	}
	if c, err := shellCommand(json.RawMessage(`{"command":"ls"}`)); err != nil || c != "ls" {
		t.Errorf("got %q, %v", c, err)
	}
}

func TestShellResultIsRecordedAndPrependedToTheNextMessage(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo(""))
	mod, out := shellClaude(t, "")
	r := startHost(t, c, mod)
	id := f.push("shell", []byte(`{"command":"echo hello-from-shell"}`))
	i, evs := f.waitEvent(isType("host", "host/shell"))
	ev := evs[i]
	var got shellResult
	if err := json.Unmarshal(ev.Payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.Command != "echo hello-from-shell" || got.ExitCode != 0 || !strings.Contains(got.Output, "hello-from-shell") {
		t.Errorf("host/shell payload = %+v", got)
	}
	f.push("message", stream.UserMessage("next"))
	f.waitEvent(isType("owner", "user"))
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "hello-from-shell") || !strings.Contains(string(written), "next") {
		t.Errorf("claude read %s, want the shell output before the message", written)
	}
	for _, e := range f.sorted() {
		if e.Source == "owner" && strings.Contains(string(e.Payload), "hello-from-shell") {
			t.Errorf("the owner event holds the shell notes: %s", e.Payload)
		}
	}
	acked := false
	for _, a := range f.ackedIDs() {
		acked = acked || a == id
	}
	if !acked {
		t.Errorf("shell command %s not acked", id)
	}
}

func TestResumeNoteIsPrependedToTheFirstMessageOnly(t *testing.T) {
	t.Parallel()
	info := newInfo("")
	info.Resume = true
	info.ResumeNote = "NOTE-RECREATED\n---\n"
	f, c := newFakeServer(t, info)
	mod, out := shellClaude(t, "")
	r := startHost(t, c, mod)
	f.push("message", stream.UserMessage("first"))
	f.waitEvent(isType("owner", "user"))
	f.push("message", stream.UserMessage("second"))
	f.waitEvent(func(e model.AgentEvent) bool {
		return e.Source == "owner" && strings.Contains(string(e.Payload), "second")
	})
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(written)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "NOTE-RECREATED") || !strings.Contains(lines[0], "first") ||
		strings.Contains(lines[1], "NOTE-RECREATED") {
		t.Errorf("claude read %s, want the note before the first message only", written)
	}
	for _, e := range f.sorted() {
		if e.Source == "owner" && strings.Contains(string(e.Payload), "NOTE-RECREATED") {
			t.Errorf("the owner event holds the note: %s", e.Payload)
		}
	}
}
