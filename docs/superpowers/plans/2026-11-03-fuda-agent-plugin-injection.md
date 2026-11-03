# Agent plugin injection Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every task agent session gets the fuda plugin (MCP tools, skill, SessionStart hook) from the fuda binary itself, whatever the owner's `claude` setup contains.

**Architecture:** `plugins/embed.go` embeds `plugins/fuda`. The host writes it to `<SpoolDir>/plugin/<session>/` on each start and resume, replaces `scripts/fuda` with a wrapper that carries the server URL, the token and the absolute binary path, and passes `--plugin-dir`. The server tells the host whether to inject (task sessions only) through a new `inject_plugin` field of the host info.

**Tech Stack:** Go 1.26.

**Spec:** `docs/superpowers/specs/2026-11-03-fuda-agent-plugin-injection-design.md` (section numbers below refer to it). It refines `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` 4.4.

## Global Constraints

- Plugin dir: `<SpoolDir>/plugin/<session id>/`, removed and rewritten on every host start. Directories `0700`, `scripts/fuda` `0700`.
- Injection only when `AgentHostInfo.InjectPlugin` is true, which the manager sets for task sessions and never for chats.
- No `--settings`, no `--strict-mcp-config`, no new config key.
- The token never enters claude's environment (`AgentEnv` stays as it is). It lives only in `scripts/fuda`.
- Commits: English, Conventional Commits, one per task. Files end with a newline. Comments explain why. Never write tracker IDs into the repository.
- Inside the sandbox `git commit` fails on GPG. Re-run the same command with `dangerouslyDisableSandbox: true`. Never pass `--no-gpg-sign`.
- Reading files in this worktree from Bash may need `dangerouslyDisableSandbox: true` (read gap). Prefer the Read tool.

## Review Focus

- A single quote in the URL or token cannot break out of the wrapper script.
- No token in the wrapper when the host has none, and nothing about the token in `host/start` events (the argv recorded there holds only the directory).
- Resume rewrites the directory. A chat never gets `--plugin-dir`.
- The embedded tree equals `plugins/fuda` on disk.

## Files

- Create `plugins/embed.go`, `plugins/embed_test.go`: the embed and the equality test.
- Create `internal/agent/host/plugin.go`, `plugin_test.go`: `WritePlugin`.
- Modify `internal/agent/host/host.go`: `Config` gets `PluginRoot` data, `ClaudeArgs` takes the plugin dir, `Run` writes the plugin.
- Modify `internal/cli/agent_host.go`: pass binary path and token to the host config.
- Modify `internal/model/agent.go`, `internal/agent/manager.go`: `InjectPlugin`.
- Modify `internal/agent/manager.go` (`RemoveOldFiles`): remove `plugin/<session>`.
- Regenerate OpenAPI and `web/src/api/schema` (see `make ci`'s `openapi-check`).
- Modify docs listed in spec section 6.

## Task 1: Embed the plugin

**Files:** `plugins/embed.go`, `plugins/embed_test.go`

- [x] Write `TestEmbeddedMatchesDisk`: walk `plugins/fuda` on disk (`os.DirFS("fuda")`) and the embedded FS, compare the file lists and bytes. Run it, see it fail (package missing).
- [x] Create `plugins/embed.go`: `package plugins`, `//go:embed all:fuda` into `var files embed.FS`, `func FS() fs.FS` returning `fs.Sub(files, "fuda")`.
- [x] Run the test, see it pass. Commit `feat(plugins): embed the fuda Claude Code plugin`.

## Task 2: Write the plugin for a session

**Files:** `internal/agent/host/plugin.go`, `internal/agent/host/plugin_test.go`

`func WritePlugin(src fs.FS, dir, binary, url, token string) error`

- [x] Tests first, with a small fake `fs.FS` (`fstest.MapFS`) that includes `.claude-plugin/plugin.json`, `scripts/fuda` and `hooks/hooks.json`:
  - writes every file with its content except `scripts/fuda`, and the hidden directory too
  - `scripts/fuda` is the wrapper: starts with `#!/bin/sh`, contains `exec '<binary>' "$@"`, `FUDA_URL='<url>'`, and `FUDA_TOKEN='<token>'`, mode `0700`
  - empty token: no `FUDA_TOKEN` in the script
  - a URL or token containing `'` is escaped as `'\''` (run the script with `/bin/sh` against a stub binary that prints its env to prove the value round-trips)
  - a stale file in `dir` from an earlier write is gone afterwards
  - directories are `0700`
- [x] See them fail, implement (`os.RemoveAll(dir)`, `os.MkdirAll(dir, 0o700)`, `fs.WalkDir`), see them pass.
- [x] Commit `feat(agent): write the embedded fuda plugin for a session`.

## Task 3: Pass --plugin-dir

**Files:** `internal/model/agent.go`, `internal/agent/manager.go`, `internal/agent/host/host.go`, `internal/agent/host/host_test.go`, `internal/cli/agent_host.go`

- [x] Tests first: `ClaudeArgs(info, pluginDir)` adds `--plugin-dir <dir>` only when the dir is non-empty (extend `TestClaudeArgs`, and assert a chat call with an empty dir has no flag). Manager test: the host info of a task session has `InjectPlugin` true, of a chat false.
- [x] Add `InjectPlugin bool` (`json:"inject_plugin"`, with a `doc:`) to `AgentHostInfo`. Set it in the manager's host-info function for task sessions (the chat branch returns before, so leave it false there).
- [x] `host.Config` gets `Binary string`, `URL string`, `Token string`, filled by `hostConfig` (`os.Executable()`, `FUDA_URL`, `FUDA_TOKEN`). Remember `Client` is built from the same values.
- [x] In `Run`, before building argv: if `info.InjectPlugin && cfg.SpoolDir != ""`, call `WritePlugin(plugins.FS(), filepath.Join(cfg.SpoolDir, "plugin", cfg.SessionID), ...)`. On error record `host/warning` with `fuda plugin not injected: <err>` and use an empty dir. Without a spool dir (tests, memory only) skip silently.
- [x] Update every `ClaudeArgs` caller. Verify `fuda agent stub-claude` accepts `--plugin-dir` (add a test in the existing stub test if there is one, else a short one).
- [x] Regenerate OpenAPI and the web schema, run `make ci`. Commit `feat(agent): inject the fuda plugin into task sessions`.

## Task 4: Clean up

**Files:** `internal/agent/manager.go`, its test

- [x] Test first: `RemoveOldFiles` also removes `plugin/<session>` for a session it removes the spool of, and keeps it for newer ones.
- [x] Implement next to the spool removal. Commit `fix(agent): remove a finished session's plugin copy with its spool`.

## Task 5: Check with real claude, then docs

- [x] Build `bin/fuda`, start a throwaway server (`FUDA_DATA_DIR=$(mktemp -d)`, a token, `[agent]` defaults) on a spare port, and run `fuda agent host` through a real session as in the session design section 7 spikes, or use the stand-in: run `claude -p --plugin-dir <dir written by WritePlugin> --output-format stream-json --verbose` and read `system/init` (plugins show `fuda@inline`, one `plugin:fuda:fuda` server `connected`). Needs `dangerouslyDisableSandbox: true` (the sandbox cannot run claude). Never point it at the production data.
- [x] Temporarily register `claude mcp add fuda -- <binary> mcp stdio` in a throwaway scope, run the same check, record whether `mcp__fuda__*` and `mcp__plugin_fuda_fuda__*` both appear, then remove the registration. Write the result into spec section 4.
- [x] Docs per spec section 6, including the `AGENTS.md` status paragraph. Commit `docs: describe fuda plugin injection into agent sessions`.
- [x] `make ci`, quote the result.
