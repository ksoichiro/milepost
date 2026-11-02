# Agent merge only Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Merge the selected pull requests of a task's agent sessions from the Agent tab without finishing the sessions, removing worktrees or moving the task.

**Architecture:** `Manager.Merge` shares the candidate check and merge loop with `Manager.Finish` through one helper. `POST /api/v1/tasks/{id}/merge` maps it. The web UI gets a "Merge" toolbar button and a `MergeDialog` built like `FinishDialog` without the status select.

**Tech Stack:** Go 1.26, Huma v2, React 19 + TypeScript.

**Spec:** `docs/superpowers/specs/2026-11-02-fuda-agent-merge-only-design.md`

## Global Constraints

- `Finish` keeps its behavior and its existing tests stay green unchanged.
- Merge never touches sessions, worktrees or the task status. It needs a non-empty `merge` list.
- Same per-task lock, error mapping (422, 409, 502 with `merged`) and `finish_available` gate as finish.
- Test first. Commits are Conventional Commits in English, one per task, and never mention fuda task IDs. Files end with a newline.
- Run `make ci` before the final claim and quote the result.

## Review Focus

- The extracted helper changes nothing for `Finish`, including the partial-merge comment text and `restartSiblingWatches` calls (Task 1).
- A failed merge after some succeeded reports them as merged and leaves sessions untouched (Task 1).

---

### Task 1: Manager.Merge

**Files:**
- Modify: `internal/agent/manager.go`
- Test: `internal/agent/finish_test.go`

**Interfaces:**
- Produces: `func (m *Manager) Merge(ctx context.Context, actor string, id model.DisplayID, merge []string) (*MergeResult, error)`, `type MergeResult struct { Task *model.TaskDetail; Merged []string }` (JSON `task`, `merged`).

- [x] **Step 1: Write failing tests** next to the Finish tests, with the same fakes: merges the selected pull requests and leaves session states, worktrees and task status unchanged; empty list, unknown URL and unmergeable URL are `ErrInvalid` with nothing merged; an already merged session pull request is skipped; a failed second merge returns `*FinishError` with the first in `Merged`, adds the comment, and restarts sibling watches; it returns `ErrConflict` while the lock is held; a comment records the merge.
- [x] **Step 2: Run them and see them fail.** `go test ./internal/agent -run Merge`
- [x] **Step 3: Extract the helper** from `Finish` (validation of `merge` against `candidates`, the merge loop with the partial failure comment, `restartSiblingWatches`) and make `Finish` call it. Run the existing Finish tests: still green.
- [x] **Step 4: Implement `Merge`** on the helper: reject an empty list, take the lock, merge, comment "Merged <urls> from agent sessions.", reload and return the task.
- [x] **Step 5: Run `go test -race ./internal/agent` and commit** `feat(agent): merge pull requests without finishing`.

### Task 2: API endpoint

**Files:**
- Modify: `internal/server/api_agent.go`, `web/openapi.json`, `web/src/api/schema.d.ts` (generated)
- Test: `internal/server/api_agent_test.go`

**Interfaces:**
- Produces: `POST /api/v1/tasks/{id}/merge`, body `{merge: string[]}`, answer `agent.MergeResult`. Operation ID `merge-task-agent-pull-requests`.

- [x] **Step 1: Write failing tests** beside the finish endpoint tests: success, 422 (empty list, bad URL), 409 while a finish runs, 502 body carries `merged`, unavailable without the token, `checkMergedSoon` is asked for the merged URLs also on a failure after merging.
- [x] **Step 2: Run and see them fail.**
- [x] **Step 3: Register the endpoint** next to finish, with the same hand-declared 500/502 responses (a 500 means the pull requests were merged but the merge could not be recorded on the task) and the same error mapping.
- [x] **Step 4: `make openapi`**, then `go test -race ./internal/server`. Commit `feat(server): add the merge endpoint`.

### Task 3: Web: MergeDialog and toolbar button

**Files:**
- Create: `web/src/features/agent/MergeDialog.tsx`, `web/src/features/agent/MergeDialog.test.tsx`
- Modify: `web/src/api/mutations.ts`, `web/src/api/types.ts` (if it re-exports result types), `web/src/features/agent/AgentToolbar.tsx`, `web/src/features/agent/AgentToolbar.test.tsx` (if it exists)

**Interfaces:**
- Produces: `useMergeTask(taskId)` posting `{merge}` to `/api/v1/tasks/{id}/merge`; on success it refetches the task, its pull requests and the finish candidates (not the agent sessions list, which does not change).

- [x] **Step 1: Write failing tests** modeled on `FinishDialog.test.tsx`: mergeable pull requests start selected, an unmergeable one is disabled with its reason, the button is disabled with none selected, success shows "Merged N pull request(s). The agent sessions are kept.", failure shows the error and "Already merged: ...", no open pull request shows the empty message; the toolbar shows "Merge" next to "Merge and finish" under the same condition.
- [x] **Step 2: Run and see them fail.** `pnpm --dir web test`
- [x] **Step 3: Implement** `useMergeTask`, `MergeDialog` (reuse `StartPaseoDialog.module.css` and `FinishDialog.module.css` classes) and the button.
- [x] **Step 4: Check the toolbar at phone width.** If the buttons do not fit, apply the fallback in spec section 2 and say so in the PR.
- [x] **Step 5: `pnpm --dir web lint`, tests, commit** `feat(web): add a Merge button to the agent toolbar`.

### Task 4: Docs and verification

**Files:**
- Modify: `AGENTS.md` (Status paragraph), `README.md` (only if it describes Merge and finish), `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (one line in 4.10 pointing here)

- [x] **Step 1: Update the docs.**
- [ ] **Step 2: `make ci`** and quote the result. Try the flow with `make preview` against a throwaway database if a session with a pull request can be set up; otherwise say it was not tried by hand.
- [ ] **Step 3: Commit** `docs: describe merge without finish`, push, open the pull request and record it with `link_pull_request`.
