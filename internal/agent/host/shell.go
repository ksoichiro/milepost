package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/agent/stream"
)

const (
	// shellTimeout limits one "!" command from the message box.
	shellTimeout = 2 * time.Minute
	// shellOutputMax is the output size above which only both ends are kept.
	shellOutputMax = 64 << 10
	shellKeepEnds  = 16 << 10
)

// shellResult is the payload of a host/shell event.
type shellResult struct {
	Command    string `json:"command"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// shellNotes holds the shell results the agent has not seen yet. They are put
// in front of the next message, because a shell command must not start a turn.
type shellNotes struct {
	mu    sync.Mutex
	notes []shellResult
	// note is the server's resume note (AgentHostInfo.ResumeNote), put
	// before the first message only.
	note string
}

func (n *shellNotes) add(r shellResult) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, r)
}

func (n *shellNotes) take() (string, []shellResult) {
	n.mu.Lock()
	defer n.mu.Unlock()
	note, out := n.note, n.notes
	n.note, n.notes = "", nil
	return note, out
}

// shellCommand reads the command out of a "shell" command's line.
func shellCommand(line json.RawMessage) (string, error) {
	var in struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(line, &in); err != nil {
		return "", fmt.Errorf("shell command line: %w", err)
	}
	if strings.TrimSpace(in.Command) == "" {
		return "", fmt.Errorf("shell command line: empty command")
	}
	return in.Command, nil
}

// runShell runs a command with sh in dir and returns its result. The process
// group is killed when the limit or ctx ends the run.
func runShell(ctx context.Context, command, dir string, environ []string, limit time.Duration) shellResult {
	res := shellResult{Command: command}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = environ
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	start := time.Now()
	if err := cmd.Start(); err != nil {
		res.Output = err.Error()
		res.ExitCode = -1
		return res
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		err = <-done
		res.TimedOut = ctx.Err() == context.DeadlineExceeded
	}
	res.DurationMS = time.Since(start).Milliseconds()
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err != nil && res.ExitCode == 0 {
		res.ExitCode = -1
	}
	res.Output, res.Truncated = cutOutput(out.String())
	return res
}

// cutOutput keeps the first and last shellKeepEnds bytes of long output.
func cutOutput(s string) (string, bool) {
	if len(s) <= shellOutputMax {
		return s, false
	}
	head := s[:shellKeepEnds]
	for len(head) > 0 && !utf8.ValidString(head) {
		head = head[:len(head)-1]
	}
	tail := s[len(s)-shellKeepEnds:]
	for len(tail) > 0 && !utf8.ValidString(tail) {
		tail = tail[1:]
	}
	return head + fmt.Sprintf("\n[... %d bytes omitted ...]\n", len(s)-len(head)-len(tail)) + tail, true
}

// shellPrefix is the text put before the next message to tell the agent what
// the owner ran.
func shellPrefix(notes []shellResult) string {
	var b strings.Builder
	b.WriteString("The user ran these shell commands in the worktree:\n")
	for _, n := range notes {
		status := fmt.Sprintf("exit code %d", n.ExitCode)
		if n.TimedOut {
			status = "timed out"
		}
		fmt.Fprintf(&b, "\n$ %s\n(%s)\n%s\n", n.Command, status, strings.TrimRight(n.Output, "\n"))
	}
	b.WriteString("\n---\n")
	return b.String()
}

// withShellNotes puts the resume note and pending shell results in front of a
// message line. A line that cannot be rewritten is returned unchanged.
func (h *host) withShellNotes(line []byte) []byte {
	note, notes := h.notes.take()
	if len(notes) > 0 {
		note += shellPrefix(notes)
	}
	if note == "" {
		return line
	}
	out, err := stream.PrependText(line, note)
	if err != nil {
		h.logf("shell notes not added to the message: %v", err)
		return line
	}
	return out
}

// startShell runs a shell command in the background. The command is acked
// before this is called, so a long run never meets the server's ack wait.
func (h *host) startShell(ctx context.Context, command string) {
	go func() {
		res := runShell(ctx, command, h.worktree, h.environ, shellTimeout)
		h.notes.add(res)
		h.record("host", "host/shell", mustJSON(res))
	}()
}
