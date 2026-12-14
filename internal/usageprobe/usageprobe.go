// Package usageprobe reads the current plan usage straight from the claude and
// codex CLIs, for when no agent session has reported it lately. The result has
// the shape of a session's rate_limit_info, so the store keeps it like one.
package usageprobe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/codex"
	"github.com/ksoichiro/milepost/internal/model"
)

// ErrUnavailable means the CLI is not installed where milepost looks for it.
var ErrUnavailable = errors.New("cli not available")

const (
	claudeTimeout = 60 * time.Second
	// maxLine bounds one stream-json line; assistant lines can be long.
	maxLine = 4 << 20
	prompt  = "Reply with OK."
)

// Prober runs the CLIs found by Path.
type Prober struct {
	// Path returns the resolved binary of "claude" or "codex", empty when missing.
	Path func(name string) string
	// Reason says why a binary was not found; optional.
	Reason func(name string) string
}

// Probe returns the rate_limit_info of the backend's account.
func (p Prober) Probe(ctx context.Context, backend string) (json.RawMessage, error) {
	if backend == "" {
		backend = model.AgentBackendClaude
	}
	path := ""
	if p.Path != nil {
		path = p.Path(backend)
	}
	if path == "" {
		msg := backend + " was not found on the server machine"
		if p.Reason != nil {
			if r := p.Reason(backend); r != "" {
				msg = r
			}
		}
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, msg)
	}
	switch backend {
	case model.AgentBackendCodex:
		return codex.ReadRateLimits(ctx, path)
	case model.AgentBackendClaude:
		return ProbeClaude(ctx, path)
	}
	return nil, fmt.Errorf("unknown backend %q", backend)
}

// claudeArgs is the cheapest run that still makes claude print its plan usage:
// no tools, no MCP servers, no session file, and reads confined like Refine's.
// The event comes with the first API response, so the one-line prompt is all
// that is spent.
func claudeArgs() []string {
	return []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
	}
}

// ProbeClaude runs claude at path once and returns the rate_limit_info of the
// first rate_limit_event it prints.
func ProbeClaude(ctx context.Context, path string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, claudeTimeout)
	defer cancel()
	dir, err := os.MkdirTemp("", "milepost-usage-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cmd := exec.CommandContext(ctx, path, claudeArgs()...) //nolint:gosec // path comes from binary detection
	cmd.Dir = dir
	cmd.Stdin = bytes.NewBufferString(prompt)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start claude: %w", err)
	}
	info, scanErr := findRateLimitInfo(out)
	// Done with the event, or with the output: end the process either way.
	cancel()
	_ = cmd.Wait()
	if info != nil {
		return info, nil
	}
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("claude did not report usage in time")
	}
	if scanErr != nil {
		return nil, scanErr
	}
	return nil, errors.New("claude reported no usage (is it signed in?)")
}

// findRateLimitInfo reads stream-json lines until a rate_limit_event that has
// plan windows, and returns its rate_limit_info.
func findRateLimitInfo(r io.Reader) (json.RawMessage, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var ev struct {
			Type string          `json:"type"`
			Info json.RawMessage `json:"rate_limit_info"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "rate_limit_event" {
			continue
		}
		var info struct {
			Windows json.RawMessage `json:"unifiedWindows"`
		}
		if json.Unmarshal(ev.Info, &info) != nil {
			continue
		}
		if w := bytes.TrimSpace(info.Windows); len(w) > 0 && w[0] == '{' {
			return ev.Info, nil
		}
	}
	return nil, sc.Err()
}
