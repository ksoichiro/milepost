// Package paseo wraps the Paseo CLI, which starts coding agents. fuda only
// shells out to it with an argv list, never through a shell.
package paseo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	// AppPath is where the Paseo desktop app bundles its CLI. launchd starts
	// the server with a minimal PATH, so the CLI is often not on PATH.
	AppPath = "/Applications/Paseo.app/Contents/Resources/bin/paseo"

	otherTimeout = 15 * time.Second
	// maxCapture bounds what is kept of each output stream.
	maxCapture = 1 << 20

	// unconfirmedMsg is returned when `paseo run` may have created the agent
	// but fuda cannot tell, so a blind retry could start a duplicate.
	unconfirmedMsg = "Paseo may have started the agent, but fuda could not confirm it. Check Paseo before trying again."
)

// Variables so tests can shorten them.
var (
	runTimeout = 60 * time.Second
	// killGrace is how long Wait may linger on pipes after the process exited
	// or the group was killed.
	killGrace = 2 * time.Second
)

// appPath is a variable so tests do not depend on Paseo.app being installed.
var appPath = AppPath

// Model is one model of a provider.
type Model struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Thinking        []string `json:"thinking"`
	DefaultThinking string   `json:"default_thinking"`
}

// Provider is an available agent provider with its models.
type Provider struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	DefaultMode string  `json:"default_mode"`
	Models      []Model `json:"models"`
}

// RunInput describes one `paseo run`. Empty Provider, Model and Thinking
// mean Paseo's default.
type RunInput struct {
	Cwd, Title, Prompt        string
	Labels                    map[string]string
	Provider, Model, Thinking string
}

// Runner is what the server needs from Paseo.
type Runner interface {
	Providers(ctx context.Context) ([]Provider, error)
	EnsureProject(ctx context.Context, path string) error
	Run(ctx context.Context, in RunInput) (agentID string, err error)
	Open(ctx context.Context, agentID string) error
}

// Error is a failure reported by Paseo (non-zero exit or a JSON error object).
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// CLI runs the paseo binary at Bin.
type CLI struct{ Bin string }

// NewCLI returns a Runner backed by the binary at bin.
func NewCLI(bin string) *CLI { return &CLI{Bin: bin} }

// Resolve finds the paseo binary: the configured path, then PATH, then
// AppPath. A configured path that does not exist is an error rather than a
// silent fallback, so a typo in the config is visible. The error text is
// shown to the user as the status reason.
func Resolve(configured string, lookPath func(string) (string, error)) (string, error) {
	if configured != "" {
		if !isFile(configured) {
			return "", fmt.Errorf("configured Paseo path %s does not exist", configured)
		}
		return configured, nil
	}
	if p, err := lookPath("paseo"); err == nil {
		return p, nil
	}
	if isFile(appPath) {
		return appPath, nil
	}
	return "", fmt.Errorf("Paseo CLI not found: tried PATH and %s", appPath) //nolint:staticcheck // shown to the user as a sentence
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

type providerJSON struct {
	Provider    string `json:"provider"`
	Label       string `json:"label"`
	Status      string `json:"status"`
	DefaultMode string `json:"defaultMode"`
}

type modelJSON struct {
	ID                      string   `json:"id"`
	Model                   string   `json:"model"`
	ThinkingOptionIDs       []string `json:"thinkingOptionIds"`
	DefaultThinkingOptionID string   `json:"defaultThinkingOptionId"`
}

// Providers lists the available providers with their models.
func (c *CLI) Providers(ctx context.Context) ([]Provider, error) {
	ctx, cancel := context.WithTimeout(ctx, otherTimeout)
	defer cancel()
	out, err := c.exec(ctx, "provider", "ls", "--json")
	if err != nil {
		return nil, err
	}
	var list []providerJSON
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, &Error{Message: "paseo provider ls returned output fuda could not read"}
	}
	providers := []Provider{}
	for _, p := range list {
		if p.Status != "available" {
			continue
		}
		mout, err := c.exec(ctx, "provider", "models", p.Provider, "--json")
		if err != nil {
			return nil, err
		}
		var ms []modelJSON
		if err := json.Unmarshal(mout, &ms); err != nil {
			return nil, &Error{Message: "paseo provider models returned output fuda could not read"}
		}
		models := make([]Model, 0, len(ms))
		for _, m := range ms {
			thinking := m.ThinkingOptionIDs
			if thinking == nil {
				thinking = []string{}
			}
			models = append(models, Model{ID: m.ID, Label: m.Model, Thinking: thinking, DefaultThinking: m.DefaultThinkingOptionID})
		}
		providers = append(providers, Provider{ID: p.Provider, Label: p.Label, DefaultMode: p.DefaultMode, Models: models})
	}
	return providers, nil
}

// EnsureProject registers path with Paseo unless it is already listed. It is
// not known whether `paseo run --new-workspace` registers an unknown
// directory itself, so the check is always done.
func (c *CLI) EnsureProject(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, otherTimeout)
	defer cancel()
	out, err := c.exec(ctx, "project", "ls", "--json")
	if err != nil {
		return err
	}
	var projects []struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(out, &projects); err != nil {
		return &Error{Message: "paseo project ls returned output fuda could not read"}
	}
	for _, p := range projects {
		if p.Path == path {
			return nil
		}
	}
	_, err = c.exec(ctx, "project", "create", path)
	return err
}

// Run starts an agent without waiting for it and returns its ID.
func (c *CLI) Run(ctx context.Context, in RunInput) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	args := []string{
		"run", "--no-wait", "--json",
		"--cwd", in.Cwd, "--new-workspace", "worktree",
		// The = form keeps a title starting with "-" from being read as a flag.
		"--title=" + in.Title,
	}
	keys := make([]string, 0, len(in.Labels))
	for k := range in.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+in.Labels[k])
	}
	for _, f := range [][2]string{{"--provider", in.Provider}, {"--model", in.Model}, {"--thinking", in.Thinking}} {
		if f[1] != "" {
			args = append(args, f[0], f[1])
		}
	}
	// "--" ends flag parsing so a prompt starting with "-" stays a prompt.
	args = append(args, "--", in.Prompt)

	out, err := c.exec(ctx, args...)
	if err != nil {
		// A timeout may have hit after Paseo created the agent.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", &Error{Message: unconfirmedMsg + " (paseo run timed out)"}
		}
		return "", err
	}
	var res struct {
		ID    string `json:"id"`
		Agent struct {
			ID string `json:"id"`
		} `json:"agent"`
	}
	_ = json.Unmarshal(out, &res)
	switch {
	case res.ID != "":
		return res.ID, nil
	case res.Agent.ID != "":
		return res.Agent.ID, nil
	}
	// Exit 0 means the agent most likely exists, so do not invite a retry.
	return "", &Error{Message: unconfirmedMsg + " (paseo run returned no agent id)"}
}

// Open shows the agent in the Paseo app.
func (c *CLI) Open(ctx context.Context, agentID string) error {
	ctx, cancel := context.WithTimeout(ctx, otherTimeout)
	defer cancel()
	_, err := c.exec(ctx, "agent", "open", agentID)
	return err
}

// exec runs paseo and returns stdout. A non-zero exit or a JSON error object
// on stdout becomes an *Error carrying Paseo's own message.
func (c *CLI) exec(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr capBuffer
	cmd := exec.CommandContext(ctx, c.Bin, args...) //nolint:gosec // path comes from owner config
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// A new process group lets us kill paseo and anything it spawned; the
	// default CommandContext kill only reaches the direct child.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = killGrace

	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return nil, &Error{Message: "Paseo CLI not found at " + c.Bin + "."}
		}
		return nil, &Error{Message: err.Error()}
	}
	waitErr := cmd.Wait()
	// The real paseo is a sh wrapper that execs a helper, and a descendant can
	// keep the pipes open after paseo itself exited 0. Wait then reports
	// ErrWaitDelay although the output is complete.
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		waitErr = nil
	}

	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &Error{Message: "paseo " + args[0] + " timed out."}
		}
		return nil, ctx.Err()
	}
	var env struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	// Arrays and non-JSON output fail this decode, which is fine: only an
	// object with an error member is a Paseo error.
	if json.Unmarshal(stdout.Bytes(), &env) == nil && env.Error != nil && env.Error.Message != "" {
		return nil, &Error{Message: env.Error.Message}
	}
	if waitErr != nil {
		msg := strings.TrimSpace(string(stderr.Bytes()))
		if msg == "" {
			msg = strings.TrimSpace(string(stdout.Bytes()))
		}
		if msg == "" {
			msg = "paseo " + args[0] + " failed: " + waitErr.Error()
		}
		return nil, &Error{Message: msg}
	}
	return stdout.Bytes(), nil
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
