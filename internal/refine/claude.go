package refine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

const (
	// maxCapture bounds what is kept of each output stream.
	maxCapture = 1 << 20
	outputJSON = `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"}},"required":["title","body"]}`
	// killGrace is how long Wait may linger on pipes after the group is killed.
	killGrace = 2 * time.Second
)

const (
	reasonInvalidOutput = "Claude returned output fuda could not read."
	reasonAuth          = "Claude Code is not signed in. Run `claude` on the server machine and sign in."
	reasonOther         = "Refine failed."
)

// ClaudeRunner runs the claude binary at Path.
type ClaudeRunner struct {
	Path    string
	Timeout time.Duration
}

// argv is pinned by a test. --restricted and --safe-mode confine reads to the
// working directory and keep the owner's CLAUDE.md and MCP servers out; do not
// swap in --bare, which cannot use the subscription sign-in.
func (r ClaudeRunner) argv() []string {
	return []string{
		"-p", "--output-format", "json",
		"--json-schema", outputJSON,
		"--restricted", "--safe-mode",
		"--tools", "Read,Grep,Glob",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
	}
}

// Run executes claude in workDir with the prompt on stdin.
func (r ClaudeRunner) Run(ctx context.Context, in Input, workDir string) (Output, error) {
	text, err := Prompt(in)
	if err != nil {
		return Output{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}

	runCtx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()

	var stdout, stderr capBuffer
	cmd := exec.CommandContext(runCtx, r.Path, r.argv()...) //nolint:gosec // path comes from owner config
	cmd.Dir = workDir
	cmd.Stdin = strings.NewReader(text)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// A new process group lets us kill claude and anything it spawned; the
	// default CommandContext kill only reaches the direct child.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = killGrace

	if err := cmd.Start(); err != nil {
		return Output{}, startError(err, r.Path, workDir)
	}
	waitErr := cmd.Wait()

	if ctx.Err() != nil {
		return Output{}, &Error{Kind: model.RefineErrorOther, Reason: "Refine was cancelled."}
	}
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	exit := 0
	if waitErr != nil {
		exit = -1
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exit = ee.ExitCode()
		}
	}
	if e := classify(exit, stdout.Bytes(), stderr.Bytes(), timedOut, r.Timeout); e != nil {
		return Output{}, e
	}
	return parseResult(stdout.Bytes())
}

func startError(err error, path, workDir string) *Error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		// exec reports a missing working directory the same way as a missing binary.
		if _, statErr := os.Stat(workDir); statErr != nil {
			return &Error{Kind: model.RefineErrorRepoMissing, Reason: "Repository path " + workDir + " does not exist."}
		}
		return &Error{Kind: model.RefineErrorNotFound, Reason: "claude not found at " + path + "."}
	}
	return &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
}

type resultJSON struct {
	IsError          bool             `json:"is_error"`
	Result           string           `json:"result"`
	StructuredOutput *json.RawMessage `json:"structured_output"`
}

// parseResult reads the proposal from structured_output. Apply never
// re-validates, so empty values are rejected here.
func parseResult(stdout []byte) (Output, error) {
	invalid := &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	var res resultJSON
	if err := json.Unmarshal(stdout, &res); err != nil || res.StructuredOutput == nil {
		return Output{}, invalid
	}
	var out struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal(*res.StructuredOutput, &out); err != nil {
		return Output{}, invalid
	}
	if strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.Body) == "" {
		return Output{}, invalid
	}
	return Output{Title: out.Title, Body: out.Body}, nil
}

// classify maps a finished process to a failure kind, or nil when the run
// succeeded. Patterns come from the recorded samples in testdata.
func classify(exitCode int, stdout, stderr []byte, timedOut bool, timeout time.Duration) *Error {
	if timedOut {
		return &Error{Kind: model.RefineErrorTimeout, Reason: "Took longer than " + formatDuration(timeout) + "."}
	}
	var res resultJSON
	parsed := json.Unmarshal(stdout, &res) == nil
	if parsed && res.IsError {
		lower := strings.ToLower(res.Result)
		switch {
		case strings.Contains(res.Result, "Not logged in") || strings.Contains(res.Result, "/login"):
			return &Error{Kind: model.RefineErrorAuth, Reason: reasonAuth}
		case strings.Contains(lower, "limit"):
			return &Error{Kind: model.RefineErrorUsageLimit, Reason: "Claude usage limit reached. (" + res.Result + ")"}
		default:
			return &Error{Kind: model.RefineErrorAPI, Reason: res.Result}
		}
	}
	if exitCode == 0 {
		return nil
	}
	detail := string(stderr)
	if detail == "" {
		detail = string(stdout)
	}
	return &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: detail}
}

// formatDuration prints 5m instead of 5m0s.
func formatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// capBuffer keeps the first maxCapture bytes and drops the rest, so a runaway
// process cannot exhaust memory.
type capBuffer struct{ buf bytes.Buffer }

func (c *capBuffer) Write(p []byte) (int, error) {
	if room := maxCapture - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (c *capBuffer) Bytes() []byte { return c.buf.Bytes() }
