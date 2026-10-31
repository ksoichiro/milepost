# Agent Defaults Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Server-wide defaults for the agent Model, Effort and Mode, set from Preferences, `config.toml` or the environment, that prefill the Start agent dialog.

**Architecture:** The choice lists live in `internal/model`. `config.Load` reads `[agent] model/effort/mode`. The store keeps the Preferences values in the `settings` table. The refine manager, which already owns `GET`/`PATCH /api/v1/settings`, validates, probes a changed model and returns stored and config values. The web dialog resolves the effective default and compares it with the default remembered next to the last choice.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-defaults-design.md`

## Global Constraints

- Choices: model `fable opus sonnet haiku`, effort `low medium high xhigh max`, mode `auto acceptEdits manual plan`. Empty means unset.
- A start request without a value still means the Claude Code default. The server does not apply the defaults.
- A model equal to the stored one is not probed.
- Validate everything and probe before writing anything.

### Task 1: Choice lists and config keys

**Files:** `internal/model/agentdefaults.go` (+ test), `internal/agent/manager.go`, `internal/config/config.go` (+ test), `README.md`

- [x] Test: `NormalizeAgentModel/Effort/Mode` trim, accept the choices and `""`, refuse others.
- [x] Test: `config.Load` reads `[agent] model/effort/mode` and `FUDA_AGENT_MODEL/EFFORT/MODE`, refuses an unknown value naming the key.
- [x] Implement, point `agent.PermissionModes` at the model list, add README rows.

### Task 2: Store

**Files:** `internal/store/settings.go` (+ test)

- [x] Test: `AgentDefaults` is empty by default, `SetAgentDefaults` stores, clears with `""`, leaves nil fields alone, refuses an unknown value.
- [x] Implement.

### Task 3: Settings API

**Files:** `internal/model/refine.go`, `internal/refine/manager.go` (+ test), `internal/cli/server.go`, `internal/server/api_settings_test.go`, `web/openapi.json`, `web/src/api/schema.d.ts`

- [x] Test: `Settings` returns stored and config agent values. `UpdateSettings` probes a changed model, skips the probe for the stored model, refuses an invalid effort without writing, refuses a model with no claude (503) and stores nothing when the probe fails.
- [x] Implement, pass the config values from `internal/cli/server.go`, `make openapi`.

### Task 4: Preferences form

**Files:** `web/src/features/preferences/ServerSection.tsx` (+ test)

- [x] Test: the selects show stored values, label the unset option with the config value, Save sends all three, an error is shown.
- [x] Implement.

### Task 5: Start agent dialog

**Files:** `web/src/features/agent/choices.ts` (+ test), `web/src/features/agent/StartAgentDialog.tsx` (+ test), `web/src/lib/preferences.ts` (+ test)

- [x] Test: `resolveAgentChoices` keeps a remembered choice whose remembered default equals the current one, takes the default otherwise, treats a missing remembered default as unset.
- [x] Test: the dialog prefills from the settings, and starting remembers the defaults.
- [x] Implement.

### Task 6: Docs

- [x] Agent sessions design 4.9 pointer, AGENTS.md status line.
- [x] `make ci`.
