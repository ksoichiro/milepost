package host

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// loginEnvTimeout bounds the login shell run, so a profile that waits for
// input cannot hang the host.
const loginEnvTimeout = 10 * time.Second

// LoginEnv returns the environment of the owner's login shell, read with
// `<shell> -l -c 'env -0'`, so claude sees the PATH and variables it would
// see in a terminal even though the server runs under launchd.
func LoginEnv(shell string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), loginEnvTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, shell, "-l", "-c", "env -0").Output()
	if err != nil {
		return nil, fmt.Errorf("read login shell environment from %s: %w", shell, err)
	}
	var env []string
	for i, kv := range bytes.Split(out, []byte{0}) {
		s := string(kv)
		if i == 0 {
			// A profile that prints a banner puts it in front of the first
			// variable; the banner ends with a newline.
			if j := strings.LastIndexByte(s, '\n'); j >= 0 && validEntry(s[j+1:]) {
				s = s[j+1:]
			}
		}
		if validEntry(s) {
			env = append(env, s)
		}
	}
	if len(env) == 0 {
		return nil, fmt.Errorf("read login shell environment from %s: no variables", shell)
	}
	return env, nil
}

func validEntry(kv string) bool {
	k, _, ok := strings.Cut(kv, "=")
	return ok && k != "" && !strings.ContainsAny(k, " \t\n")
}

// AgentEnv returns base with FUDA_AGENT_ID set to the session and without the
// variables that belong to whoever started the server: Claude Code's markers for its own children (a server started
// from inside an agent, as previews are, would pass them on), the server
// token, and the Anthropic API credentials and endpoint. Without the latter
// claude uses the owner's claude.ai sign-in, so an agent never bills beyond
// the subscription (design section 2, anti-goals).
func AgentEnv(base []string, sessionID string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "CLAUDECODE", k == "FUDA_TOKEN", k == "FUDA_AGENT_ID",
			k == "ANTHROPIC_API_KEY", k == "ANTHROPIC_AUTH_TOKEN", k == "ANTHROPIC_BASE_URL",
			strings.HasPrefix(k, "CLAUDE_CODE_"):
			continue
		}
		out = append(out, kv)
	}
	// claude emits session_state_changed only with this set. It is dropped with
	// the other CLAUDE_CODE_ variables above, so set it again on purpose.
	return append(out, "FUDA_AGENT_ID="+sessionID, "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1")
}

// CodexActor is the actor of writes a Codex session makes through the fuda CLI.
const CodexActor = "codex"

// CodexEnv returns base for a Codex process: without the OpenAI credentials
// and endpoint, so Codex uses the owner's ChatGPT sign-in and never bills an
// API key (design section 2, anti-goals), and with FUDA_ACTOR naming Codex.
// A nil base means the host's own environment.
func CodexEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID", "FUDA_ACTOR", "FUDA_TOKEN":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "FUDA_ACTOR="+CodexActor)
}

// codexReadTools are the fuda MCP tools that only read. An Ask chat gets
// these and nothing else: Codex has no per-tool deny list like Claude's
// --disallowedTools, the chat never asks for approval, and the other tools can
// write tasks.
var codexReadTools = []string{"list_projects", "list_tasks", "search_tasks", "get_task", "list_milestones", "list_statuses", "list_task_types"}

// CodexMCPArgs returns the `-c` overrides that give a Codex process the fuda
// MCP server, run through the wrapper script that holds the server URL and
// token (WritePlugin). Codex starts MCP servers itself, outside its shell
// sandbox, so the server reaches 127.0.0.1 without any network setting.
// readOnly limits the server to codexReadTools.
func CodexMCPArgs(wrapper string, readOnly bool) []string {
	args := []string{
		"-c", "mcp_servers.fuda.command=" + strconv.Quote(wrapper),
		"-c", `mcp_servers.fuda.args=["mcp","stdio","--actor","` + CodexActor + `"]`,
	}
	if readOnly {
		quoted := make([]string, len(codexReadTools))
		for i, n := range codexReadTools {
			quoted[i] = strconv.Quote(n)
		}
		args = append(args, "-c", "mcp_servers.fuda.enabled_tools=["+strings.Join(quoted, ",")+"]")
	}
	return args
}
