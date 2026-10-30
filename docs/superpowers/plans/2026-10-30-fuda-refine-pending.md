# fuda refine pending Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mark task list rows that have a refine proposal waiting, and let the owner dismiss a proposal without applying it.

**Architecture:** A nullable `refinements.dismissed_at` column and a computed `Task.refine_pending` flag in the shared task SELECT. A store method and a POST endpoint dismiss a proposal. The web UI adds a Dismiss button on the proposal card, a Sparkles marker on rows, and refreshes the lists when a run finishes.

**Tech Stack:** Go 1.26, SQLite (modernc), goose, Huma v2, React 19 + TypeScript, TanStack Query, msw + vitest.

**Spec:** `docs/superpowers/specs/2026-10-30-fuda-refine-pending-design.md`

## Global Constraints

- Pending = the newest `succeeded` refinement (by `started_at`) has neither `applied_at` nor `dismissed_at`. A later `running` or `failed` run does not hide it.
- JSON names: `dismissed_at` on Refinement, `refine_pending` on Task.
- Endpoint `POST /api/v1/tasks/{id}/refinements/{rid}/dismiss`, operation ID `dismiss-refinement`, returns the task.
- Activity `refine` with new value `dismissed`; event `refinement.dismissed`.
- Dismissed is final: apply and dismiss both return 409 for it.
- Dismiss does not change the task's title, body or `updated_at`.
- UI copy: button "Dismiss", folded label "Refine proposal (dismissed)", disabled Apply label "Dismissed", row marker tooltip and accessible name "Refine proposal waiting", activity line "<actor> dismissed a refine proposal".
- No fuda task IDs in files, commits, branches or PRs.
- `make ci` passes at the end of every task.

## Review Focus

- A newer failed run after a succeeded one: the task stays pending (Task 1 test).
- An older unapplied proposal superseded by a newer applied one: not pending (Task 1 test).
- Tasks with no refinements, or only a running one: not pending, and the list query still returns them (Task 1 test).
- Apply after dismiss, and dismiss after apply: 409, not a silent second write (Task 1 test).
- A run finishing in a tab that did not start it (no toast): the list still refreshes so the marker appears (Task 4 test).

---

### Task 1: Store and model

**Files:**
- Create: `internal/store/migrations/00004_refine_dismiss.sql`
- Modify: `internal/model/refine.go`, `internal/model/model.go`, `internal/store/refine.go`, `internal/store/task.go`
- Test: `internal/store/refine_test.go`
- Also commit the spec and this plan with this task.

**Interfaces:**
- Produces: `model.Refinement.DismissedAt *time.Time` (`json:"dismissed_at"`), `model.Task.RefinePending bool` (`json:"refine_pending"`), `func (s *Store) DismissRefinement(ctx context.Context, actor string, id model.DisplayID, rid string) (*model.Task, error)`.

- [ ] **Step 1: Write failing tests** in `internal/store/refine_test.go`, reusing `refineSetup`, `succeededRefinement`, `eventCount`, `mustTask`, `mustDisplayID`:
  - `TestDismissRefinementMarksDismissed`: dismiss by `alice`, then `GetTask`: `Refinements[0].DismissedAt != nil`; title and body unchanged; `UpdatedAt` equal to the value before dismissing; last activity row is field `refine`, new value `dismissed`, actor `alice`; `eventCount(t, s, "refinement.dismissed") == 1`; the returned task has `RefinePending == false`.
  - `TestDismissRefinementConflicts`: table like `TestApplyRefinementConflicts` covering running, failed, already applied, already dismissed. All `ErrConflict`.
  - `TestApplyDismissedRefinementConflicts`: dismiss, then `ApplyRefinement` returns `ErrConflict`.
  - `TestDismissRefinementWrongTask`: other task's rid and a missing rid return `ErrNotFound`.
  - `TestRefinePending`: build tasks and check `RefinePending` through both `GetTask` and `ListTasks`:
    - no refinements: false
    - only running: false
    - succeeded: true
    - succeeded then applied: false
    - succeeded then dismissed: false
    - succeeded, then a later failed run: true
    - succeeded, then a later succeeded that gets applied: false
    - succeeded, then a later succeeded left open: true

- [ ] **Step 2: Run** `go test ./internal/store -run 'Dismiss|RefinePending'`. Expected: compile failure (no `DismissRefinement`, no `RefinePending`).

- [ ] **Step 3: Implement.**
  - Migration: goose Up `ALTER TABLE refinements ADD COLUMN dismissed_at TEXT;`, Down drops it.
  - Add `dismissed_at` to the refinement column list and `scanRefinement`.
  - Append a `refine_pending` expression to `taskCols` (and the scan in `scanTask`), following the pending rule in Global Constraints: the newest succeeded row for `t.id` exists with both timestamps null. Check every query that uses `taskCols` or `scanTask` still scans the same column count.
  - `DismissRefinement` mirrors `ApplyRefinement`'s lookup and checks (now also `dismissed_at` set → `ErrConflict`), sets `dismissed_at` and the refinement's `updated_at`, appends the activity, writes the event, and returns the task re-read by display ID (not through `updateTaskTx`, so the task's `updated_at` stays).
  - `ApplyRefinement`: also reject a dismissed row with `ErrConflict`.

- [ ] **Step 4: Run** `go test ./internal/store`. Expected: PASS.

- [ ] **Step 5: Commit** `feat(store): dismiss refine proposals and flag pending ones`

### Task 2: API and client

**Files:**
- Modify: `internal/server/api_refine.go`, `internal/client/client.go`, `web/openapi.json`, `web/src/api/schema.d.ts` (regenerated)
- Test: `internal/server/api_refine_test.go`

**Interfaces:**
- Consumes: `Store.DismissRefinement` (Task 1).
- Produces: `func (c *Client) DismissRefinement(ctx context.Context, id, rid string) (*model.Task, error)`; OpenAPI path `/api/v1/tasks/{id}/refinements/{rid}/dismiss`.

- [ ] **Step 1: Write failing tests.**
  - `TestDismissRefinementOverHTTP`, shaped like `TestApplyRefinementOverHTTP`: after a succeeded run, `GetTask` shows `RefinePending == true`; `c.DismissRefinement` returns a task with `RefinePending == false`; a second dismiss gives `apiStatus == 409`.
  - Add `"dismiss"` to the map in `TestRefineEndpointsWithoutManagerAre503`.

- [ ] **Step 2: Run** `go test ./internal/server -run 'Dismiss|WithoutManager'`. Expected: compile failure.

- [ ] **Step 3: Implement** the handler next to apply (same input type, 503 when `s.refine == nil`, `mapErr`), and the client method next to `ApplyRefinement`. Run `make openapi`.

- [ ] **Step 4: Run** `go test ./internal/... && make openapi-check`. Expected: PASS, no diff after regeneration is committed.

- [ ] **Step 5: Commit** `feat(server): add the dismiss refinement endpoint`

### Task 3: Dismiss in the proposal card

**Files:**
- Modify: `web/src/api/mutations.tasks.ts`, `web/src/features/refine/RefineCard.tsx`, `web/src/features/refine/fixtures.ts` (`dismissed_at: null`), `web/src/features/task-detail/Activity.tsx`, `web/src/test/handlers.ts` (`refine_pending: false` in the task builder) and any other `Task` fixture the type check flags.
- Test: `web/src/features/refine/RefineCard.test.tsx`, the existing Activity test file.

**Interfaces:**
- Consumes: the regenerated schema (Task 2).
- Produces: `useDismissRefinement(id: string, prefix: string)`, a mutation taking the refinement ID, settling exactly like `useApplyRefinement` (`invalidateTask(qc, prefix, id)` and `refineStatus`).

- [ ] **Step 1: Write failing tests** in `RefineCard.test.tsx`:
  - `proposalCardDismisses`: click "Dismiss" posts to `*/api/v1/tasks/MOD-1/refinements/:rid/dismiss` with the run's ID. No `window.confirm` call.
  - `dismissedProposalIsFolded`: `refinement({ dismissed_at: "2026-10-24T12:00:00Z" })` renders the summary "Refine proposal (dismissed)", the Apply button reads "Dismissed" and is disabled, and there is no "Dismiss" button.
  - `foldedProposalsHaveNoDismiss`: applied and superseded cards have no "Dismiss" button.
  - In the Activity test: a `refine` row with new value `dismissed` renders "<actor> dismissed a refine proposal".

- [ ] **Step 2: Run** `pnpm --dir web test -- RefineCard Activity`. Expected: FAIL.

- [ ] **Step 3: Implement.** Fold reason order: applied, dismissed, superseded. Apply and Dismiss are both disabled while either mutation is pending. Dismiss uses the same button style as Apply.

- [ ] **Step 4: Run** `make web-lint web-test`. Expected: PASS.

- [ ] **Step 5: Commit** `feat(web): dismiss a refine proposal from its card`

### Task 4: Row marker and list refresh

**Files:**
- Modify: `web/src/features/tasks/TaskRow.tsx`, `web/src/features/tasks/TaskRow.module.css`, `web/src/features/refine/refineTracking.ts`
- Modify docs: `AGENTS.md` (Status paragraph naming the spec and plan, like the others), `docs/superpowers/specs/2026-10-25-fuda-refine-design.md` (one-line pointer in 4.7 to the new spec).
- Test: `web/src/features/tasks/TaskList.test.tsx`, `web/src/features/refine/refineTracking.test.tsx`

**Interfaces:**
- Consumes: `Task.refine_pending` (Task 2).

- [ ] **Step 1: Write failing tests.**
  - `TaskList.test.tsx` `pendingRefineRowsShowMarker`: with `refine_pending: true` on one task, that row contains an element with accessible name "Refine proposal waiting"; another row does not.
  - `refineTracking.test.tsx` `finishedRunRefreshesTaskLists`: seed a `["tasks", "MOD", ...]` query, finish an untracked run with notifications off (`finishRun("MOD-5", false, ...)`), expect the seeded list query to be invalidated (`queryClient.getQueryState(key)?.isInvalidated` true, or a refetch counted by an msw handler).

- [ ] **Step 2: Run** `pnpm --dir web test -- TaskList refineTracking`. Expected: FAIL.

- [ ] **Step 3: Implement.**
  - TaskRow: after `InlineTitle`, render lucide `Sparkles` (size 14) in a `span` with class `refinePending`, `title` and `aria-label` "Refine proposal waiting", only when `task.refine_pending`. CSS: `flex: none`, accent color; in the stacked layout give it `order: 1` so it stays on line one beside the title.
  - refineTracking: when `gone` is non-empty, `qc.invalidateQueries({ queryKey: ["tasks"] })` once, before and independent of the toast and notification checks.

- [ ] **Step 4: Run** `make ci`. Expected: PASS. Then `make preview TASK=<task ID>` for the owner to try it.

- [ ] **Step 5: Commit** `feat(web): mark rows with a pending refine proposal`
