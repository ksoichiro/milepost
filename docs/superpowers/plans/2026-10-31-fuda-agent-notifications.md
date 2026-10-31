# fuda agent notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Raise a browser notification when a task's agent badge becomes Needs you, Your turn or Failed.

**Architecture:** A store query and a read-only endpoint list the newest non-finished session of every task with its badge and whether it waits on a question. The web app layout polls it (hidden tabs too) while a new preference is on, compares badges with the previous response and notifies on changes, reusing `lib/notifications`.

**Tech Stack:** Go 1.26, SQLite (modernc), Huma v2, React 19 + TypeScript, TanStack Query, msw + vitest.

**Spec:** `docs/superpowers/specs/2026-10-31-fuda-agent-notifications-design.md`

## Global Constraints

- Endpoint `GET /api/v1/agent-sessions/attention`, operation ID `list-agent-attention`, body `{"items": [...]}` with `session_id`, `display_id`, `project_prefix`, `title`, `badge`, `question`.
- Badge mapping is the one of the task list's `agent_state` (shared SQL, not a copy).
- Notification title `<label>: <display ID>`, body the task title, tag `agent-<session ID>-<badge>`.
- Preference `agentNotifications`, label "Notify when an agent needs you".
- No fuda task IDs in files, commits, branches or PRs.
- `make ci` passes at the end of every task.

## Review Focus

- The first response after load or after turning the preference on notifies nothing.
- idle to stopped (same Your turn badge) does not notify again.
- A finished session drops out; an older non-finished session of the same task is not reported.

---

### Task 1: Store, model and endpoint

**Files:**
- Modify: `internal/model/agent.go`, `internal/store/task.go`, `internal/store/agent.go`, `internal/server/api_agent.go`, `web/openapi.json`, `web/src/api/schema.d.ts`
- Test: `internal/store/agent_test.go`, `internal/server/api_agent_test.go`

- [x] Test: `AgentAttention` returns the newest non-finished session per task with its badge; `question` is true only for a needs_you session whose newest can_use_tool request is AskUserQuestion; finished sessions are left out.
- [x] Implement: factor the badge `CASE` out of `taskCols` into a constant used by both queries; add `model.AgentAttention` and `Store.AgentAttention`.
- [x] Test and implement the endpoint; regenerate `openapi.json` and the web schema.
- [x] `make ci`, commit `feat(agent): list the sessions that wait for the owner`.

### Task 2: Preference and notifications

**Files:**
- Modify: `web/src/lib/preferences.ts`, `web/src/lib/notifications.ts`, `web/src/api/queries.ts`, `web/src/features/preferences/PreferencesScreen.tsx`, `web/src/features/shell/AppLayout.tsx`
- Create: `web/src/features/agent/agentAlerts.ts`, `web/src/features/agent/agentAlerts.test.tsx`
- Test: `web/src/lib/preferences.test.ts`, `web/src/features/preferences/PreferencesScreen.test.tsx`

- [x] Tests for the transitions, baseline, labels, tag, click, attended close, close on open, no polling while off, and the toggle.
- [x] Implement `useAgentAttention` (poll 10 s while working, 30 s otherwise, in background, enabled only when on) and `useAgentAlerts`, mount it in `AppLayout`.
- [x] Update the web design 4.13 preference list, the agent sessions design's later stages, and README if it lists preferences.
- [x] `make ci`, commit `feat(web): notify when an agent needs the owner`.
