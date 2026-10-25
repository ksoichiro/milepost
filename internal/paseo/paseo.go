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
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/oklog/ulid/v2"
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

// newStartID makes the value of the fuda_start label. It is a variable so
// tests can fix it.
var newStartID = func() string { return ulid.Make().String() }

// appPath is a variable so tests do not depend on Paseo.app being installed.
var appPath = AppPath

// Model is one model of a provider.
type Model struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Thinking        []string `json:"thinking"`
	DefaultThinking string   `json:"default_thinking"`
}

// Mode is a permission mode an agent can run in.
type Mode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Provider is an available agent provider with its models. Modes comes from
// an existing agent of the provider, so it is empty until one exists.
type Provider struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	DefaultMode string  `json:"default_mode"`
	Modes       []Mode  `json:"modes"`
	Models      []Model `json:"models"`
}

// RunInput describes one `paseo run`. Empty Provider, Model, Thinking and
// Mode mean Paseo's default.
type RunInput struct {
	Cwd, Title, Prompt        string
	Labels                    map[string]string
	Provider, Model, Thinking string
	Mode                      string
}

// Runner is what the server needs from Paseo.
type Runner interface {
	Providers(ctx context.Context) ([]Provider, error)
	EnsureProject(ctx context.Context, path string) error
	Run(ctx context.Context, in RunInput) (agentID string, err error)
	Open(ctx context.Context, agentID string) error
	// RenameWorkspace gives the agent's workspace a readable title.
	RenameWorkspace(ctx context.Context, agentID, title string) error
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
		providers = append(providers, Provider{ID: p.Provider, Label: p.Label, DefaultMode: p.DefaultMode, Modes: []Mode{}, Models: models})
	}
	if len(providers) > 0 {
		c.fillModes(ctx, providers)
	}
	return providers, nil
}

type agentJSON struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Created  string `json:"created"`
}

var agoRE = regexp.MustCompile(`(\d+)\s*(second|minute|hour|day|week|month|year)`)

var unitSeconds = map[string]int{
	"second": 1, "minute": 60, "hour": 3600, "day": 86400,
	"week": 7 * 86400, "month": 30 * 86400, "year": 365 * 86400,
}

// ageSeconds reads ls's relative "created" text ("3 hours ago"). Text it
// cannot read counts as very old so it never wins "newest".
func ageSeconds(created string) int {
	m := agoRE.FindStringSubmatch(created)
	if m == nil {
		if strings.Contains(created, "now") {
			return 0
		}
		return int(^uint(0) >> 1)
	}
	n, _ := strconv.Atoi(m[1])
	return n * unitSeconds[m[2]]
}

// fillModes sets Modes on each provider from the AvailableModes of its newest
// agent. `provider ls` only gives mode labels as one string, so an existing
// agent is the only source of mode IDs. Failures leave Modes empty: the
// dialog then just hides the Mode select.
func (c *CLI) fillModes(ctx context.Context, providers []Provider) {
	out, err := c.exec(ctx, "ls", "-g", "--json")
	if err != nil {
		return
	}
	var agents []agentJSON
	if json.Unmarshal(out, &agents) != nil {
		return
	}
	for i := range providers {
		best := -1
		for j, a := range agents {
			if a.ID == "" || strings.SplitN(a.Provider, "/", 2)[0] != providers[i].ID {
				continue
			}
			if best < 0 || ageSeconds(a.Created) < ageSeconds(agents[best].Created) {
				best = j
			}
		}
		if best < 0 {
			continue
		}
		iout, err := c.exec(ctx, "inspect", agents[best].ID, "--json")
		if err != nil {
			continue
		}
		var info struct {
			AvailableModes []Mode `json:"AvailableModes"`
		}
		if json.Unmarshal(iout, &info) == nil && info.AvailableModes != nil {
			providers[i].Modes = info.AvailableModes
		}
	}
}

// RenameWorkspace titles the workspace that holds the agent. The workspace is
// found by the agent's cwd because no command maps an agent to its workspace.
func (c *CLI) RenameWorkspace(ctx context.Context, agentID, title string) error {
	ctx, cancel := context.WithTimeout(ctx, otherTimeout)
	defer cancel()
	out, err := c.exec(ctx, "inspect", agentID, "--json")
	if err != nil {
		return err
	}
	var info struct {
		Cwd string `json:"Cwd"`
	}
	if json.Unmarshal(out, &info) != nil || info.Cwd == "" {
		return &Error{Message: "paseo inspect returned no cwd for the agent"}
	}
	out, err = c.exec(ctx, "workspace", "ls", "--json")
	if err != nil {
		return err
	}
	var list []struct {
		WorkspaceID string `json:"workspaceId"`
		Cwd         string `json:"cwd"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return &Error{Message: "paseo workspace ls returned output fuda could not read"}
	}
	for _, w := range list {
		if w.Cwd == info.Cwd {
			_, err := c.exec(ctx, "workspace", "rename", w.WorkspaceID, title)
			return err
		}
	}
	return &Error{Message: "no Paseo workspace has the agent's directory " + info.Cwd}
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
	// The run output may not carry the agent ID, so each start gets a unique
	// label to find the agent again with `paseo ls --label`.
	startID := newStartID()
	labels := map[string]string{}
	for k, v := range in.Labels {
		labels[k] = v
	}
	labels["fuda_start"] = startID
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+labels[k])
	}
	for _, f := range [][2]string{{"--provider", in.Provider}, {"--model", in.Model}, {"--thinking", in.Thinking}, {"--mode", in.Mode}} {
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
		ID      string `json:"id"`
		AgentID string `json:"agentId"`
		Agent   struct {
			ID string `json:"id"`
		} `json:"agent"`
	}
	_ = json.Unmarshal(out, &res)
	switch {
	case res.ID != "":
		return res.ID, nil
	case res.AgentID != "":
		return res.AgentID, nil
	case res.Agent.ID != "":
		return res.Agent.ID, nil
	}
	if lout, lerr := c.exec(ctx, "ls", "-g", "--label", "fuda_start="+startID, "--json"); lerr == nil {
		var found []agentJSON
		if json.Unmarshal(lout, &found) == nil && len(found) == 1 && found[0].ID != "" {
			return found[0].ID, nil
		}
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
	// A server started from inside a Paseo agent would otherwise make every
	// new agent a child of that agent.
	cmd.Env = childEnv(os.Environ())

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

// childEnv drops the caller's agent identity and keeps the rest (PASEO_HOME
// included).
func childEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		if strings.HasPrefix(e, "PASEO_AGENT_ID=") || strings.HasPrefix(e, "PASEO_AGENT_CWD=") {
			continue
		}
		out = append(out, e)
	}
	return out
}
