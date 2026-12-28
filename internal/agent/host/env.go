package host

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// AgentEnv returns base with MILEPOST_AGENT_ID set to the session and without the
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
		case k == "CLAUDECODE", k == "MILEPOST_TOKEN", k == "MILEPOST_TOKEN_FILE", k == "MILEPOST_AGENT_ID",
			k == "ANTHROPIC_API_KEY", k == "ANTHROPIC_AUTH_TOKEN", k == "ANTHROPIC_BASE_URL",
			strings.HasPrefix(k, "CLAUDE_CODE_"):
			continue
		}
		out = append(out, kv)
	}
	// claude emits session_state_changed only with this set. It is dropped with
	// the other CLAUDE_CODE_ variables above, so set it again on purpose.
	return append(out, "MILEPOST_AGENT_ID="+sessionID, "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1")
}

// CheckpointEnv returns base with Claude Code's file checkpoints switched on,
// unless the session is read-only. Checkpoints are what lets a rewind restore
// the worktree files (`claude --rewind-files`) and are recorded only with this
// set. A chat cannot write files and a rewind never restores them there, so it
// would only pay for checkpoints it cannot use. It is separate from AgentEnv
// because whether the session is read-only is known only after the host asked
// the server for its info.
func CheckpointEnv(base []string, readOnly bool) []string {
	if readOnly {
		return base
	}
	return append(slices.Clip(base), "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=1")
}

// CodexActor is the actor of writes a Codex session makes through the milepost CLI.
const CodexActor = "codex"

// CodexEnv returns base for a Codex process: without the OpenAI credentials
// and endpoint, so Codex uses the owner's ChatGPT sign-in and never bills an
// API key (design section 2, anti-goals), and with MILEPOST_ACTOR naming Codex.
// A nil base means the host's own environment.
func CodexEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID", "MILEPOST_ACTOR", "MILEPOST_TOKEN":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "MILEPOST_ACTOR="+CodexActor)
}

func envGet(env []string, k string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], k+"="); ok {
			return v
		}
	}
	return ""
}

// CodexGoCaches returns the Go build cache and module cache directories, which
// the Codex workspace-write sandbox must be able to write for `make ci`
// (the golangci-lint build and go test). They are derived the way the go
// command does, without running it: GOCACHE, else the per-OS user cache
// directory plus go-build; GOMODCACHE, else the first GOPATH entry (default
// ~/go) plus pkg/mod. Without HOME and an explicit setting, that one is
// omitted. goos is runtime.GOOS.
func CodexGoCaches(env []string, goos string) []string {
	home := envGet(env, "HOME")
	var roots []string
	if c := envGet(env, "GOCACHE"); c != "" {
		roots = append(roots, c)
	} else if home != "" {
		switch {
		case goos == "darwin":
			roots = append(roots, filepath.Join(home, "Library", "Caches", "go-build"))
		case envGet(env, "XDG_CACHE_HOME") != "":
			roots = append(roots, filepath.Join(envGet(env, "XDG_CACHE_HOME"), "go-build"))
		default:
			roots = append(roots, filepath.Join(home, ".cache", "go-build"))
		}
	}
	if m := envGet(env, "GOMODCACHE"); m != "" {
		roots = append(roots, m)
	} else if gp := envGet(env, "GOPATH"); gp != "" {
		roots = append(roots, filepath.Join(filepath.SplitList(gp)[0], "pkg", "mod"))
	} else if home != "" {
		roots = append(roots, filepath.Join(home, "go", "pkg", "mod"))
	}
	return roots
}

// CodexWritableRoots returns the `-c` override that makes roots writable in
// Codex's workspace-write sandbox, or nil without roots. Codex takes one value
// per key, so every root goes into a single override.
func CodexWritableRoots(roots ...string) []string {
	var quoted []string
	for _, r := range roots {
		if r != "" {
			quoted = append(quoted, strconv.Quote(r))
		}
	}
	if len(quoted) == 0 {
		return nil
	}
	return []string{"-c", "sandbox_workspace_write.writable_roots=[" + strings.Join(quoted, ",") + "]"}
}

// CodexPnpmStore returns env with pnpm's store directory pinned, and that
// directory, which CodexWritableRoots makes writable in Codex's
// workspace-write sandbox. Without both, pnpm finds it cannot hard-link into
// its home directory (only the worktree is writable), puts a fresh
// `.pnpm-store` in the worktree and downloads every package again. Pinning the
// store lets the sandbox open just the store, not all of pnpm's home with its
// global bin directory.
// The default is the one pnpm uses: PNPM_HOME, else the per-OS data
// directory. A store directory the owner set is kept. goos is runtime.GOOS.
// Without HOME nothing changes and the store is empty.
func CodexPnpmStore(env []string, goos string) ([]string, string) {
	get := func(k string) string { return envGet(env, k) }
	const storeKey = "pnpm_config_store_dir"
	store := get(storeKey)
	out := env
	if store == "" {
		home := get("PNPM_HOME")
		if home == "" {
			h := get("HOME")
			if h == "" {
				return env, ""
			}
			switch {
			case goos == "darwin":
				home = filepath.Join(h, "Library", "pnpm")
			case get("XDG_DATA_HOME") != "":
				home = filepath.Join(get("XDG_DATA_HOME"), "pnpm")
			default:
				home = filepath.Join(h, ".local", "share", "pnpm")
			}
		}
		store = filepath.Join(home, "store")
		out = append(slices.Clip(env), storeKey+"="+store)
	}
	return out, store
}

// ChatMilepostTools are the milepost MCP tools an Ask chat may call without an
// approval card. Everything milepost holds can be edited back afterwards, so the
// tools that create or change tasks, comments, links, branches and milestones
// are listed along with the ones that read. The delete tools (not undoable,
// and a task delete takes its comments and links with it) and
// restart_agent_session (affects the running session) are left out on purpose.
// create_project is listed because a project can be archived and its new
// repository directory does no harm; the launch flow confirms with the owner
// before calling it (project launch design 4).
// Claude's --allowedTools and Codex's enabled_tools both take this one list.
// Codex has no per-tool deny list and never asks, so a tool missing here is
// unusable there.
var ChatMilepostTools = []string{
	"list_projects", "list_tasks", "search_tasks", "get_task", "list_milestones", "list_labels", "list_statuses", "list_task_types",
	"create_task", "update_task", "move_task", "move_task_to_project",
	"add_comment", "update_comment",
	"link_tasks", "unlink_tasks", "link_pull_request", "record_branch",
	"create_milestone", "update_milestone",
	"create_project",
}

// HelpMilepostTools are the milepost MCP tools a help chat may call: only the one that
// returns milepost's own documentation. The chat answers questions about using
// milepost, so it needs no task data, and it gets no approval cards.
var HelpMilepostTools = []string{"get_usage_docs"}

// AllMilepostTools is every tool of the milepost MCP server. A help chat denies each
// one that HelpMilepostTools does not name, since Claude Code asks the owner about
// a tool that is neither allowed nor denied. A test in internal/mcp fails when
// the server gains a tool this list lacks.
var AllMilepostTools = []string{
	"get_usage_docs",
	"list_projects", "list_tasks", "search_tasks", "get_task", "list_milestones", "list_labels", "list_statuses", "list_task_types",
	"create_task", "update_task", "move_task", "move_task_to_project", "delete_task",
	"add_comment", "update_comment", "delete_comment",
	"link_tasks", "unlink_tasks", "link_pull_request", "record_branch",
	"create_milestone", "update_milestone", "delete_milestone",
	"create_project",
	"restart_agent_session",
}

// TaskMilepostTools is every milepost MCP tool except restart_agent_session. An agent
// does not restart its own session: it could change its instructions (CLAUDE.md,
// hooks, the plugin) and load them at once, with nobody reviewing the change.
// The owner restarts from the Agent tab. Claude gets the same exclusion as a
// deny rule (internal/agent), Codex as this enabled_tools list.
func TaskMilepostTools() []string {
	return slices.DeleteFunc(slices.Clone(AllMilepostTools), func(n string) bool { return n == "restart_agent_session" })
}

// CodexMCPArgs returns the `-c` overrides that give a Codex process the milepost
// MCP server, run through the wrapper script that holds the server URL and
// token (WritePlugin). Codex starts MCP servers itself, outside its shell
// sandbox, so the server reaches 127.0.0.1 without any network setting.
// readOnly limits the server to ChatMilepostTools.
func CodexMCPArgs(wrapper string, readOnly bool) []string {
	if readOnly {
		return CodexMCPArgsFor(wrapper, ChatMilepostTools)
	}
	return CodexMCPArgsFor(wrapper, nil)
}

// CodexMCPArgsFor is CodexMCPArgs with the tool list given: nil leaves every
// tool enabled, anything else limits the server to those tools.
func CodexMCPArgsFor(wrapper string, tools []string) []string {
	args := []string{
		"-c", "mcp_servers.milepost.command=" + strconv.Quote(wrapper),
		"-c", `mcp_servers.milepost.args=["mcp","stdio","--actor","` + CodexActor + `"]`,
	}
	if tools != nil {
		quoted := make([]string, len(tools))
		for i, n := range tools {
			quoted[i] = strconv.Quote(n)
		}
		args = append(args, "-c", "mcp_servers.milepost.enabled_tools=["+strings.Join(quoted, ",")+"]")
	}
	return args
}

// CodexGuardArgs registers the same guard used by the plugin for task sessions.
func CodexGuardArgs(wrapper string) []string {
	command := shellQuote(wrapper) + " agent guard"
	return []string{"-c", `hooks.PreToolUse=[{matcher="Bash",hooks=[{type="command",command=` + strconv.Quote(command) + `,timeout=10}]}]`}
}
