# Agent Auto Start Override Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Force agent auto start on or off for 1 to 24 hours, whatever the windows say, from Preferences and the command palette.

**Architecture:** The override is its own `settings` row. The scheduler resolves one effective period per tick from the override, the `enabled` flag and the windows. Two endpoints set and clear it, and the status carries it to the web.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-auto-start-override-design.md`

## Global Constraints

- Hours are whole numbers from 1 to 24. No override without an end.
- A manual `on` ignores `enabled` and the windows, not `unavailable()`.
- Saving the auto start form never changes the override.
- No CLI or MCP command, no task activity.

### Task 1: Model and store

**Files:** `internal/model/autostart.go` (+ test), `internal/store/settings.go` (+ test)

- [x] Test: override validation (mode, hours 1..24).
- [x] Test: `AutoStartOverride` is nil by default, `SetAutoStartOverride` stores and replaces, `ClearAutoStartOverride` removes (also when none).
- [x] Implement.

### Task 2: Scheduler

**Files:** `internal/autostart/scheduler.go` (+ test)

- [x] Test: manual on outside a window and with `enabled` off starts a task, with period start = `since`.
- [x] Test: manual off inside a window starts nothing, running sessions untouched.
- [x] Test: an expired override is deleted and the windows apply again.
- [x] Test: tried once per override period, usage-limit stop under manual on.
- [x] Test: `Status` reports the override and the usual states otherwise.
- [x] Implement `effective`, use it in `Tick` and `Status`, add `Override` to `model.AutoStartStatus`.

### Task 3: API

**Files:** `internal/server/api_settings.go` (+ test), `web/openapi.json`, `web/src/api/schema.d.ts`

- [x] Test: PUT sets and wakes, 422 for bad mode or hours, DELETE clears, status shows the override.
- [x] Implement, `make openapi`.

### Task 4: Web

**Files:** `web/src/api/mutations.ts`, `web/src/features/preferences/AutoStartSection.tsx` (+ test), `web/src/features/palette/*` (+ test), `web/src/test/handlers.ts`

- [x] Test: status line, buttons and requests in Preferences.
- [x] Test: palette commands, the dialog, clear offered only during an override.
- [x] Implement a shared override form.

### Task 5: Wrap up

**Files:** `AGENTS.md`

- [x] `make ci`, AGENTS.md status paragraph, `make preview TASK=FUDA-136`.
