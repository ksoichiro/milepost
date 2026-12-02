# Agent plugin injection: design

Status: approved in conversation 2026-11-03, plan in
`docs/superpowers/plans/2026-11-03-fuda-agent-plugin-injection.md`.
It refines section 4.4 of
`docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` and builds
on the plugin in `docs/superpowers/specs/2026-10-29-fuda-agent-plugin-design.md`.

## 1. Intent

An agent session started by fuda (Start agent, auto start, auto resume) must
be able to read and write fuda tasks and must get fuda's usage instructions,
whatever the owner's own `claude` setup contains. Today it works only when
the owner installed the `fuda` plugin or registered the MCP server by hand.
Changing that setup, using another machine, or running a preview server
silently takes the tools away, and plugin updates reach a session only when
the owner updates the installed copy.

## 2. Decisions

- Scope: MCP tools, the `fuda-workflow` skill and the SessionStart hook. All
  three come from one mechanism, the `plugins/fuda` plugin.
- The plugin travels inside the fuda binary (`go:embed`). The host writes it
  to disk when a session starts or resumes and passes `--plugin-dir`. The
  plugin therefore always matches the server's version.
- The owner's installed `fuda@fuda` plugin needs no handling. A spike
  (2026-11-03, real claude, `system/init` event) showed that a plugin given by
  `--plugin-dir` replaces an installed plugin of the same name. Only one
  `fuda` plugin and one `plugin:fuda:fuda` MCP server remain, so the order
  is not undefined. `enabledPlugins` in `--settings` is not needed and not
  used.
- No setting to turn the injection off. Add one when someone needs it.
- Only task sessions get the plugin. A project chat is read-only, and its
  `--disallowedTools` list names claude's own write tools, not fuda's MCP
  tools. Injecting the plugin would let a chat create and edit tasks.
  Chats keep loading the owner's setup as before.
- The session design's rule "load the owner's setup like a terminal
  session" stays. The injection adds to it. It does not use
  `--strict-mcp-config` or `--safe-mode`.

## 3. Design

### 3.1 Embedding

A Go package `plugins` (file `plugins/embed.go`) embeds `all:fuda`, the
`plugins/fuda` tree, including the hidden `.claude-plugin` directory. It
exposes an `fs.FS` rooted at that tree.

### 3.2 Writing the plugin

`host.Run` calls a new function that writes the plugin to
`<SpoolDir>/plugin/<session id>/` on every start and resume. The directory
is removed first, so a new binary never leaves stale files. Mode `0700` for
directories. Files copy the embedded modes, except that `scripts/fuda` is
replaced:

```sh
#!/bin/sh
FUDA_URL='<server URL>' FUDA_TOKEN='<token>' exec '<absolute path of this fuda binary>' "$@"
```

Mode `0700`. Values are single-quote escaped. The token is omitted when the
host has none. This one file is the only place with the token and the binary
path. The plugin's `.mcp.json` and `hooks.json` already run `scripts/fuda`,
so the MCP server (`mcp stdio --actor claude-code`) and the hook
(`agent context`) get the URL, the token and the right binary without
`PATH` lookups, `~/go/bin` or the `fuda_path` plugin option. `AgentEnv`
removes `FUDA_TOKEN` from claude's environment on purpose, and that stays:
the token reaches only the plugin's processes, not claude's Bash tool.

The binary path is `os.Executable()` of the host, which is the same binary
as the server (the host is `fuda agent host`).

### 3.3 Claude arguments

`ClaudeArgs` appends `--plugin-dir <dir>` when the session is a task session
and the plugin was written. Resume passes it too. If writing fails, the host
records a `host/warning` event ("fuda plugin not injected: ...") and starts
claude without it.

### 3.4 Cleanup

The spool cleanup (session design 4.3) also removes `plugin/<session id>` for
the sessions whose spool it removes.

### 3.5 Stub claude

`fuda agent stub-claude` must accept and ignore `--plugin-dir <dir>`, so
previews and `make web-e2e` keep working.

## 4. Not done

- Handling a hand-registered MCP server named `fuda`. Checked on
  2026-11-03 with a real claude and `--mcp-config` standing in for the
  registration: `plugin:fuda:fuda` and `fuda` are both connected, so the
  tools show twice (`mcp__plugin_fuda_fuda__*` and `mcp__fuda__*`). The
  owner removes the hand-registered one, as the plugin design already
  asks. The injection does not try to detect it.
- A switch to disable the injection (see section 2).
- Chats (see section 2).

## 5. Testing

- Unit: the plugin writer produces the tree, the replaced `scripts/fuda`
  (quoting of a URL or token with a single quote, no token), `0700` modes, and
  removes stale files. `ClaudeArgs` adds `--plugin-dir` for a task session
  and not for a chat or when none was written. The stub accepts the flag.
- Embedded tree equals `plugins/fuda` (a test walks both), so the embed
  cannot go stale.
- Real claude (checked 2026-11-03, unsandboxed, throwaway server with a
  token): with the written plugin `system/init` shows `fuda@inline` and one
  connected `plugin:fuda:fuda` server, and `list_projects` returns the
  server's data through the wrapper.
- Do not run the real-claude check against production data in tests.

## 6. Documentation

- Session design 4.4: one bullet pointing here.
- `AGENTS.md` status paragraph and `deploy/README.md` (the plugin is no
  longer required for agent sessions, still needed for terminal sessions).
- Plugin design: one line saying fuda-started sessions get the plugin
  without installing it.

## 7. Codex task sessions

Codex loads no plugin, so it gets three things by other routes: the MCP
server and the Bash guard through `-c` (`CodexMCPArgs`, `CodexGuardArgs`),
and the rest through `DeveloperInstructions`.

- For a Codex task session, `hostInfo` sets `AppendSystemPrompt` to
  `CodexTaskInstructions`: the Codex ask and work rules, the SessionStart
  context and the `fuda-workflow` skill body. Claude Code task sessions, chats
  and Ask stay as they were.
- The Codex ask and work rules (`internal/agent/codex_task_prompt.txt`)
  replace the AskUserQuestion part of the ask instruction and keep its
  diagram part. Codex has no AskUserQuestion, and `request_user_input` fails
  outside Plan mode ("request_user_input is unavailable in Default mode" in
  the host log), so Codex asks at the end of its final reply with numbered
  options and ends the turn there. The rules also say to keep working until
  the owner's message is done, and that a message delegating commits, pushes,
  pull requests or merges is the explicit instruction that "do not commit or
  push without being asked" rules in `AGENTS.md` wait for. Codex reads
  `AGENTS.md` (the owner's global one and the repository's) as user
  instructions, which developer instructions outrank. Without these rules a
  Codex session ended its turn after the first passing test with only a
  progress report, uncommitted, although the Launch Template had delegated
  commit, push and the pull request.
- One source for the wording. The context comes from `agent.ProjectContext`,
  which `fuda agent context` prints too. The skill body is read from the
  embedded `plugins/fuda/skills/fuda-workflow/SKILL.md` at run time with its
  frontmatter cut off, so `SKILL.md` is the only copy.
- Language and working preferences are not added here. They stay in the
  Launch Template or `AGENTS.md`.
- Passing a skill to Codex with `-c` was not tried. Nothing in the repository
  does it, and embedding in the instructions needs no Codex feature.
