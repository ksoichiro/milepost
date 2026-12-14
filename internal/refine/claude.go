package refine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/signin"
)

const (
	// maxCapture bounds what is kept of each output stream.
	maxCapture = 1 << 20
	// The objection schema is loose (kind a plain string, no required
	// fields) so a sloppy objection is dropped in parseResult instead of
	// failing claude's schema check and with it the whole run.
	outputJSON = `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"},"objection":{"type":"object","properties":{"kind":{"type":"string"},"reason":{"type":"string"}}},"label":{"type":"string"}},"required":["title","body"]}`
	// killGrace is how long Wait may linger on pipes after the group is killed.
	killGrace = 2 * time.Second
	// defaultProbeTimeout bounds CheckModel. A probe normally takes a couple of seconds.
	defaultProbeTimeout = 60 * time.Second
	probePrompt         = "Reply with OK."
)

// unknownModelMarker is the part of claude's message for a model that does not
// exist or is not available to the account (see testdata/unknown-model.json).
const unknownModelMarker = "issue with the selected model"

const (
	reasonInvalidOutput = "Claude returned output milepost could not read."
	reasonAuth          = "Claude Code is not signed in. Run `claude` on the server machine and sign in."
	reasonOther         = "Refine failed."
)

// ClaudeRunner runs the claude binary at Path.
type ClaudeRunner struct {
	Path    string
	Timeout time.Duration
	// ProbeTimeout bounds CheckModel. Zero means defaultProbeTimeout. A field
	// rather than a constant so tests can shorten it.
	ProbeTimeout time.Duration
	// GuardPath is the milepost binary whose sort-guard command the read step of
	// an inbox sort runs as its tool guard. Empty disables the read step.
	GuardPath string
}

// argv is pinned by a test. --restricted and --safe-mode confine reads to the
// working directory and keep the owner's CLAUDE.md and MCP servers out; do not
// swap in --bare, which cannot use the subscription sign-in. An empty model
// leaves the choice to Claude Code.
func (r ClaudeRunner) argv(model string) []string {
	args := []string{
		"-p", "--output-format", "json",
		"--json-schema", outputJSON,
		"--restricted", "--safe-mode",
		"--tools", "Read,Grep,Glob",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

// argvImages is argv for a run that sends images. claude takes image blocks
// only as stream-json input, and then insists on stream-json output too (with
// --verbose), so the reply is a line stream whose "result" line resultCapture
// extracts. Every flag that confines reads stays the same as in argv.
func (r ClaudeRunner) argvImages(model string) []string {
	args := r.argv(model)
	return append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}, args[3:]...)
}

// argvStream is argv with stream-json output, for a run without images. The
// stream shows each tool call as it happens, so the run log of a run that is
// killed on timeout says where it was. The reply is read the same way as for
// images, from the "result" line.
func (r ClaudeRunner) argvStream(model string) []string {
	args := r.argv(model)
	return append([]string{"-p", "--output-format", "stream-json", "--verbose"}, args[3:]...)
}

// probeArgv keeps refine's confinement but grants no tools and no schema, so
// the probe cannot touch files and costs almost nothing.
func (r ClaudeRunner) probeArgv(model string) []string {
	return []string{
		"-p", "--output-format", "json",
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
		"--model", model,
	}
}

// Run executes claude in workDir with the prompt on stdin.
func (r ClaudeRunner) Run(ctx context.Context, in Input, workDir string) (Output, error) {
	text, ids, err := promptImages(in)
	if err != nil {
		return Output{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	args, stdin, stdout := r.argvStream(in.Model), text, outCapture(&resultCapture{})
	if len(ids) > 0 {
		refs := make([]stream.ImageRef, len(ids))
		for i, id := range ids {
			refs[i] = stream.ImageRef{ID: id, MediaType: in.Attached[id].MediaType}
		}
		line, err := stream.InlineImages(stream.UserMessageWithImages(text, refs), func(id string) ([]byte, string, error) {
			im := in.Attached[id]
			return im.Data, im.MediaType, nil
		})
		if err != nil {
			return Output{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
		}
		args, stdin, stdout = r.argvImages(in.Model), string(line)+"\n", &resultCapture{}
	}
	p, err := execBinary(ctx, r.Path, "claude", args, stdin, workDir, r.Timeout, cancelledRefine, stdout)
	if err != nil {
		return Output{}, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, r.Timeout, refineModelReason(in.Model)); e != nil {
		return Output{}, e
	}
	return parseResult(p.stdout)
}

// CheckModel runs a minimal prompt with the model in an empty temporary
// directory. The returned error is always an *Error.
func (r ClaudeRunner) CheckModel(ctx context.Context, name string) error {
	dir, err := os.MkdirTemp("", "milepost-probe-")
	if err != nil {
		return &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	timeout := r.ProbeTimeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	p, err := r.exec(ctx, r.probeArgv(name), probePrompt, dir, timeout, cancelledProbe)
	if err != nil {
		return err
	}
	unknown := "Claude cannot use model " + strconv.Quote(name) + ". Check the name, or try an alias such as sonnet or opus."
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, timeout, unknown); e != nil {
		return e
	}
	return nil
}

// processResult is what is left of a finished claude process.
type processResult struct {
	stdout, stderr []byte
	exit           int
	timedOut       bool
}

// Reasons for a cancelled ctx, worded for what was being run.
const (
	cancelledRefine = "Refine was cancelled."
	cancelledProbe  = "Model check was cancelled."
)

// refineModelReason is the reason for a model that claude rejects while
// refining. An empty name means claude rejected its own default.
func refineModelReason(name string) string {
	if name == "" {
		return "Claude cannot use its default model. Set Refine model in Preferences, or refine.model in config.toml."
	}
	return "Claude cannot use model " + strconv.Quote(name) + ". Change Refine model in Preferences, or refine.model in config.toml."
}

// exec runs claude with the given arguments and stdin, and waits for it. A
// failure to start, or a cancelled ctx, comes back as an *Error.
func (r ClaudeRunner) exec(ctx context.Context, args []string, stdin, workDir string, timeout time.Duration, cancelReason string) (processResult, error) {
	return execBinary(ctx, r.Path, "claude", args, stdin, workDir, timeout, cancelReason, &capBuffer{})
}

// execBinary runs the binary at path (called name in messages) with the given
// arguments and stdin, and waits for it. Shared by the claude and codex runners.
// stdout is what collects the standard output.
func execBinary(ctx context.Context, path, name string, args []string, stdin, workDir string, timeout time.Duration, cancelReason string, stdout outCapture) (processResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if lf := openRunLog(ctx); lf != nil {
		defer func() { _ = lf.Close() }()
		stdout = teeCapture{outCapture: stdout, log: lf}
	}

	var stderr capBuffer
	cmd := exec.CommandContext(runCtx, path, args...) //nolint:gosec // path comes from owner config
	cmd.Dir = workDir
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	// A new process group lets us kill claude and anything it spawned; the
	// default CommandContext kill only reaches the direct child.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = killGrace

	if err := cmd.Start(); err != nil {
		// Start also fails with the context's error when ctx was cancelled
		// before the process began, which is a cancellation, not a failed start.
		if ctx.Err() != nil {
			return processResult{}, &Error{Kind: model.RefineErrorOther, Reason: cancelReason}
		}
		return processResult{}, startError(err, name, path, workDir)
	}
	waitErr := cmd.Wait()
	// Wait only kills the group when the context ends. After a normal exit the
	// process may still have left children behind. ESRCH (none left) is the
	// usual case and not an error.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)

	if ctx.Err() != nil {
		return processResult{}, &Error{Kind: model.RefineErrorOther, Reason: cancelReason}
	}
	p := processResult{
		stdout:   stdout.Bytes(),
		stderr:   stderr.Bytes(),
		timedOut: errors.Is(runCtx.Err(), context.DeadlineExceeded),
	}
	// ErrWaitDelay means the process itself exited 0 but a child kept the
	// output pipes open past WaitDelay; the output read so far is complete.
	if waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay) {
		p.exit = -1
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			p.exit = ee.ExitCode()
		}
	}
	return p, nil
}

func startError(err error, name, path, workDir string) *Error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		// exec reports a missing working directory the same way as a missing binary.
		if _, statErr := os.Stat(workDir); statErr != nil {
			return &Error{Kind: model.RefineErrorRepoMissing, Reason: "Repository path " + workDir + " does not exist."}
		}
		return &Error{Kind: model.RefineErrorNotFound, Reason: name + " not found at " + path + "."}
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
	return parseProposal(*res.StructuredOutput)
}

// parseProposal reads the proposal object the runner's schema asks for.
func parseProposal(raw json.RawMessage) (Output, error) {
	invalid := &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	var out struct {
		Title     string          `json:"title"`
		Body      string          `json:"body"`
		Objection json.RawMessage `json:"objection"`
		Label     json.RawMessage `json:"label"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Output{}, invalid
	}
	if strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.Body) == "" {
		return Output{}, invalid
	}
	return Output{Title: out.Title, Body: out.Body, Objection: parseObjection(out.Objection), Label: parseLabel(out.Label)}, nil
}

// parseLabel returns the canonical name of a fixed kind label, any other name
// as written (the store keeps it only when it is one of the project's work
// kinds), or "" for no label. A wrong label must not cost the owner the
// proposal.
func parseLabel(raw json.RawMessage) string {
	var name string
	if len(raw) == 0 || json.Unmarshal(raw, &name) != nil {
		return ""
	}
	if l, ok := model.RefineLabelNamed(name); ok {
		return l.Name
	}
	name = strings.TrimSpace(name)
	if len(name) > model.MaxWorkKindName {
		return ""
	}
	return name
}

// parseObjection returns nil for anything but a known kind with a reason. A
// sloppy objection must not cost the owner the proposal.
func parseObjection(raw json.RawMessage) *model.Objection {
	var o struct {
		Kind   string `json:"kind"`
		Reason string `json:"reason"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &o) != nil {
		return nil
	}
	kind := model.ObjectionKind(o.Kind)
	if !kind.Valid() || strings.TrimSpace(o.Reason) == "" {
		return nil
	}
	return &model.Objection{Kind: kind, Reason: o.Reason}
}

// usageLimitText matches how the backends word a usage limit. A bare "limit"
// is too broad: other failures contain it, and a usage limit starts the
// automatic switch cooldown. Keep it in step with autostart.usageLimitText.
var usageLimitText = regexp.MustCompile(`(?i)usage limit|rate limit|limit reached`)

// isAuthExpired reports whether a lower-cased claude result says the login
// failed or expired, as opposed to the plain "Not logged in".
func isAuthExpired(lower string) bool { return signin.Expired(lower) }

// classify maps a finished process to a failure kind, or nil when the run
// succeeded. unknownModelReason is the reason used when claude rejects the
// model, which callers word differently. Patterns come from the recorded
// samples in testdata.
func classify(exitCode int, stdout, stderr []byte, timedOut bool, timeout time.Duration, unknownModelReason string) *Error {
	if timedOut {
		// The reason stays one fixed line (design 4.6). What the process had
		// written goes in the detail, since the kill discards it otherwise.
		return &Error{Kind: model.RefineErrorTimeout, Reason: "Took longer than " + formatDuration(timeout) + ".", Detail: timeoutDetail(stdout, stderr)}
	}
	var res resultJSON
	parsed := json.Unmarshal(stdout, &res) == nil
	if parsed && res.IsError {
		lower := strings.ToLower(res.Result)
		switch {
		case strings.Contains(res.Result, "Not logged in") || strings.Contains(res.Result, "/login"):
			return &Error{Kind: model.RefineErrorAuth, Reason: reasonAuth}
		case strings.Contains(res.Result, unknownModelMarker):
			return &Error{Kind: model.RefineErrorAPI, Reason: unknownModelReason}
		case isAuthExpired(lower):
			// Claude words an expired login differently from a missing one, and
			// the text contains "limit" ("reached its time limit"), so it must
			// be checked before the usage limit patterns.
			return &Error{Kind: model.RefineErrorAuth, Reason: reasonAuth + " (" + res.Result + ")"}
		case usageLimitText.MatchString(res.Result):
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

// outCapture collects a process's standard output.
type outCapture interface {
	io.Writer
	Bytes() []byte
}

// resultCapture keeps only the "result" line of claude's stream-json output,
// which holds the verdict. The rest (tool calls, file contents the model read)
// can exceed maxCapture and would push the result out of a plain capture. With
// no result line, the last line is kept so a failure still has a detail.
type resultCapture struct {
	partial []byte
	result  []byte
	last    []byte
}

func (c *resultCapture) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			if room := maxCapture - len(c.partial); room > 0 {
				c.partial = append(c.partial, rest[:min(room, len(rest))]...)
			}
			break
		}
		if room := maxCapture - len(c.partial); room > 0 {
			c.partial = append(c.partial, rest[:min(room, i)]...)
		}
		c.line()
		rest = rest[i+1:]
	}
	return len(p), nil
}

func (c *resultCapture) line() {
	line := bytes.TrimSpace(c.partial)
	c.partial = c.partial[:0]
	if len(line) == 0 {
		return
	}
	c.last = append(c.last[:0], line...)
	if bytes.Contains(line, []byte(`"type":"result"`)) {
		var head struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &head) == nil && head.Type == "result" {
			c.result = append(c.result[:0], line...)
		}
	}
}

func (c *resultCapture) Bytes() []byte {
	if len(bytes.TrimSpace(c.partial)) > 0 {
		c.line()
	}
	if c.result != nil {
		return c.result
	}
	return c.last
}
