# Async finish Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make Merge and finish answer `202` at once and run the merges, host stops and worktree removals in the background, with a history of background jobs and notifications for the outcome.

**Architecture:** A new `agent_jobs` table records each finish. `Manager.Finish` is split into a checking part (`PrepareFinish`, which takes the task lock) and a running part (`Run`) that a goroutine calls. The job's outcome goes to the table, a task comment on failure, and the Web Push sender through the existing `AgentAttention` hook. The web client closes the dialog on `202`, disables the toolbar while a job runs, and shows the history and a failure banner in the Agent tab.

**Tech Stack:** Go 1.26, SQLite (goose), Huma v2, React 19 + TypeScript, TanStack Query.

**Spec:** `docs/superpowers/specs/2026-11-02-fuda-async-finish-design.md` (refines section 4.10 of `2026-10-31-fuda-agent-sessions-design.md`)

## Global Constraints

- `POST /api/v1/tasks/{id}/finish` answers `202` with the job. `422` and `409` still come before the answer. The `502` and `500` answers are removed.
- Job `kind` is `finish` (`start` reserved). Job `state` is `running`, `succeeded` or `failed`.
- The task lock (`lockStart`) is taken before the answer and released when the job ends.
- On startup every `running` job becomes `failed` with the error `interrupted by a server restart`.
- Toolbar title while a job runs: `A finish is running on this task`. Dialog toast on accept: `Finishing <display ID> in the background`.
- Job polling: every 2 seconds while a `running` job exists for the task, once on load otherwise.
- Business rules live in `internal/store` and `internal/agent`, handlers only map. Test first. Commits are Conventional Commits in English, one per task, and never mention fuda task IDs. Files end with a newline.
- Migration number 00020 follows `main`, which ends at 00019 (`00019_pr_fix_turn.sql`). Renumber if it moves again (`internal/store/migrate_test.go` has a duplicate check).
- Run `make ci` before the final claim and quote the result. `make web-e2e` for Task 6.

## Review Focus

- Two finishes on one task, or a Start agent during a finish, get `409` until the job ends (Task 2).
- An unknown status or a non-candidate PR fails with `422` before any merge and leaves no job row (Task 2).
- A merge that fails after one succeeded ends `failed` with the first PR in `merged`, and the task still has the partial-merge comment (Task 2).
- A job left `running` by a crash is `failed` after the next startup, and merging again treats merged PRs as merged (Task 1, Task 2).
- The owner closes the browser tab right after pressing the button: the job still finishes and the push arrives (Task 3).

---

### Task 1: Job store

**Files:**
- Create: `internal/store/migrations/00020_agent_jobs.sql`, `internal/store/agent_job.go`, `internal/model/agent_job.go`
- Test: `internal/store/agent_job_test.go`

**Interfaces:**
- Produces (`internal/model`):
  ```go
  type AgentJob struct {
      ID, TaskID, DisplayID, Kind, State, Actor string
      Merge []string        // request: URLs to merge
      Status string         // request: status name, may be empty
      Merged []string       // result
      KeptWorktrees []string // result
      Error string          // result, empty unless failed
      CreatedAt time.Time
      FinishedAt *time.Time
  }
  ```
  JSON names are snake_case (`task_id`, `display_id`, `kept_worktrees`, `created_at`, `finished_at`). `Merge`, `Merged` and `KeptWorktrees` are never null in JSON.
- Produces (`internal/store`):
  ```go
  func (s *Store) CreateAgentJob(ctx context.Context, actor string, id model.DisplayID, kind string, merge []string, status string) (*model.AgentJob, error)
  func (s *Store) CompleteAgentJob(ctx context.Context, jobID string, merged, kept []string, jobErr string) (*model.AgentJob, error) // empty jobErr = succeeded
  func (s *Store) GetAgentJob(ctx context.Context, jobID string) (*model.AgentJob, error)
  func (s *Store) ListAgentJobs(ctx context.Context, f model.AgentJobFilter) ([]model.AgentJob, error)
  func (s *Store) FailRunningAgentJobs(ctx context.Context, reason string) (int, error)
  ```
  `model.AgentJobFilter{Task *model.DisplayID; State string; Limit int}`, newest first, `Limit` 0 means 50.

- [ ] **Step 1: Write failing tests** in `internal/store/agent_job_test.go`: `TestAgentJobCreateComplete` (create gives `running` with the request fields, complete with empty error gives `succeeded` and `FinishedAt`, with an error gives `failed`, completing twice is `ErrConflict`), `TestAgentJobList` (newest first, `Task` and `State` filters, default limit), `TestFailRunningAgentJobs` (only `running` rows change, returns the count, error text stored), `TestAgentJobUnknownTask` (`ErrNotFound`).
- [ ] **Step 2: Run** `go test ./internal/store -run AgentJob -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the migration (`agent_jobs`: `id`, `task_id` FK with `ON DELETE CASCADE`, `kind`, `state`, `actor`, `request` JSON, `result` JSON, `created_at`, `finished_at`, index on `(task_id, created_at)`), the model and the store methods. Follow `agent.go` for scanning and `withTx`. IDs are ULIDs like the other tables.
- [ ] **Step 4: Run** the same command. Expected: PASS. Also run `go test ./internal/store -count=1` for the migration duplicate check.
- [ ] **Step 5: Commit** `feat(store): record agent jobs`.

### Task 2: Manager runs finish in the background

**Files:**
- Modify: `internal/agent/manager.go` (split `Finish` at line ~1019), `internal/cli/server.go` (startup sweep)
- Test: `internal/agent/manager_finish_test.go` (extend the file that holds the current `Finish` tests)

**Interfaces:**
- Consumes: Task 1 store methods.
- Produces:
  ```go
  // StartFinish checks the request as Finish does today, takes the task lock,
  // records a running job and runs the rest in a goroutine. It returns the job.
  // Errors before the job exists are the ones Finish returned before: store.ErrNotFound,
  // store.ErrInvalid (422), store.ErrConflict (409).
  func (m *Manager) StartFinish(ctx context.Context, actor string, id model.DisplayID, merge []string, status string) (*model.AgentJob, error)
  // OnFinishDone is called by the goroutine after the job row is completed.
  // The server sets it to run checkMergedSoon. nil by default.
  func (m *Manager) SetFinishHook(fn func(job model.AgentJob))
  ```
  The existing `Finish` becomes unexported `runFinish(ctx, actor, d, toMerge, merged, status) (*FinishResult, error)` and the checks move to `prepareFinish(...)`. `FinishResult` and `FinishError` stay.

- [ ] **Step 1: Write failing tests** with the existing fake `gh` and worktree fakes: `TestStartFinishReturnsBeforeMerge` (fake `Merge` blocks on a channel, `StartFinish` returns a `running` job, releasing the channel ends it `succeeded` with `Merged`), `TestStartFinishLocksTask` (second `StartFinish` and `Start` on the task get `ErrConflict` while it runs, and work after it ends), `TestStartFinishRejectsBeforeJob` (unknown status and non-candidate URL return `ErrInvalid` and `ListAgentJobs` is empty), `TestFinishJobMergeFailure` (second of two merges fails: job `failed`, `Merged` holds the first URL, `Error` names the second, the partial-merge comment exists), `TestFinishJobFailureComment` (a failed job adds a task comment starting `Finish failed:`), `TestFinishJobSurvivesCanceledRequest` (cancel the request context after `StartFinish` returns, the job still completes).
- [ ] **Step 2: Run** `go test ./internal/agent -run 'FinishJob|StartFinish' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** the split. The goroutine uses `context.WithoutCancel(ctx)`, completes the job with `CompleteAgentJob`, adds the failure comment (actor of the request), calls `Notify` for the task's sessions as `Finish` does now, calls the hook, and always unlocks. Keep `runFinish` logic unchanged.
- [ ] **Step 4: Startup sweep.** In `internal/cli/server.go`, where the manager is built and before the server listens, call `st.FailRunningAgentJobs(ctx, "interrupted by a server restart")` and log the count. Test in `internal/cli` if a startup test exists, else cover with `TestFailRunningAgentJobs` from Task 1.
- [ ] **Step 5: Run** `go test ./internal/agent ./internal/cli -count=1`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(agent): run finish as a background job`.

### Task 3: Push notification for the outcome

**Files:**
- Modify: `internal/push/payload.go`, `internal/store/agent.go` (export a notify method), `internal/agent/manager.go` (call it)
- Test: `internal/push/payload_test.go`, `internal/agent/manager_finish_test.go`

**Interfaces:**
- Produces: `func (s *Store) NotifyAgent(a model.AgentAttention)` (wraps `notifyAgent`). Job events use `AgentAttention{SessionID: job.ID, DisplayID, ProjectPrefix, Title, Badge: "finished" | "finish_failed", Reason: error text}`.

- [ ] **Step 1: Write failing tests:** `TestNewPayloadFinished` (Badge `finished` gives title `Finished: FUDA-1`, tag `agent-<job ID>-finished`), `TestNewPayloadFinishFailed` (title `Finish failed: FUDA-1`, tag ends `-finish_failed`), `TestFinishJobNotifies` (a recording notifier sees one event per ended job, with the right badge).
- [ ] **Step 2: Run** `go test ./internal/push ./internal/agent -run 'Payload|FinishJobNotifies' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** two `NewPayload` cases and call `NotifyAgent` from the job goroutine after completion. Quiet hours and the preference already apply in the sender. Read `web/src/sw/pushScript.ts` first: the click handler opens the task by `display_id` with `tab=agent`, which fits. Check that the client preference (`agentNotifications`) is the only gate, and say so in the commit body if it is.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(push): notify when a finish job ends`.

### Task 4: HTTP API

**Files:**
- Modify: `internal/server/api_agent.go` (finish handler at line ~326), `internal/server/server.go` if the routes are registered there, `docs/openapi.json` (regenerate with the project's openapi target, see `make ci`), `web/src/api/schema.d.ts` (regenerated)
- Test: `internal/server/api_agent_test.go`

**Interfaces:**
- Consumes: `Manager.StartFinish`, `Manager.SetFinishHook`, `Store.GetAgentJob`, `Store.ListAgentJobs`.
- Produces: `POST /api/v1/tasks/{id}/finish` returning `202` with `model.AgentJob`. `GET /api/v1/agent-jobs?task=<display ID>&state=<state>&limit=<n>` returning `{"items":[AgentJob]}`. `GET /api/v1/agent-jobs/{id}` returning `AgentJob`. Operation IDs `finish-task-agent-sessions` (kept), `list-agent-jobs`, `get-agent-job`. The two GETs need no agent token check.

- [ ] **Step 1: Write failing tests:** `TestFinishAccepted` (`202`, body `state` is `running`), `TestFinishStillRejects` (unknown status `422`, concurrent finish `409`), `TestListAgentJobs` (filters, newest first, works with agent sessions unconfigured), `TestGetAgentJobNotFound` (`404`). Remove the tests of the `502` and `500` answers and `finishFailure`.
- [ ] **Step 2: Run** `go test ./internal/server -run 'Finish|AgentJob' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** the handlers. Delete `finishFailure`, `failureSchema` and the hand-written `Responses` block if nothing else uses them. In the server setup call `SetFinishHook` with a function that runs `s.checkMergedSoon(ctx, id, job.Merged)`.
- [ ] **Step 4: Regenerate** the OpenAPI file and web types with the command `make ci` uses for `openapi-check`. Run `go test ./internal/server -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): accept finish and list agent jobs`.

### Task 5: Web client

**Files:**
- Modify: `web/src/api/types.ts`, `web/src/api/queries.ts`, `web/src/api/mutations.ts` (`useFinishTask`, line ~334), `web/src/features/agent/FinishDialog.tsx`, `web/src/features/agent/useAgentStart.tsx` (busy reason), `web/src/features/task-detail/TaskHeader.tsx`, the Agent tab component (find with `grep -rn "agent-session" web/src/features/agent`)
- Create: `web/src/features/agent/AgentJobs.tsx`, `web/src/features/agent/FinishFailedBanner.tsx`, `web/src/features/agent/useFinishJobWatch.ts`
- Test: `FinishDialog.test.tsx`, `TaskHeader` or `TaskDetail.test.tsx`, `AgentJobs.test.tsx`, `FinishFailedBanner.test.tsx`, handlers in `web/src/test/handlers.ts`

**Interfaces:**
- Consumes: Task 4 endpoints and schema.
- Produces: `type AgentJob = Schemas["AgentJob"]`, `queryKeys.agentJobs(taskId: string)`, `useAgentJobs(taskId: string)` (refetch every 2000 ms while any job is `running`), `useRunningFinish(taskId): boolean`. `useFinishTask` now resolves to `AgentJob`. `agentBusyReason` gains a second argument or reads jobs so it returns `A finish is running on this task` while a job runs.

- [ ] **Step 1: Write failing tests:** `FinishDialog closes on 202 and shows the toast` (`Finishing FUDA-1 in the background`), `FinishDialog keeps open and shows the error on 422`, `toolbar disables Start agent with the finish title while a job runs`, `Shift+A shows the finish title as a toast while a job runs`, `AgentJobs lists newest first with state, merged PRs and the error`, `FinishFailedBanner shows for a failed newest job and not after a newer session started, and its button opens the dialog`, `useFinishJobWatch toasts once when a job ends` (success text `Finished FUDA-1, merged 2 pull requests`, failure shows the error).
- [ ] **Step 2: Run** `pnpm --dir web test -- FinishDialog TaskDetail AgentJobs FinishFailedBanner`. Expected: FAIL.
- [ ] **Step 3: Implement.** The dialog drops the result view and `pending` locking except during the request itself. On success call `onClose()` and the toast helper `useAgentStart.tsx` uses. The watch hook compares job states between polls, toasts on a `running` to ended change, and invalidates the task, the task list and the job list.
- [ ] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): finish in the background`.

### Task 6: e2e, docs and verification

**Files:**
- Modify: the Playwright flow that finishes a task (`grep -rn "Merge and finish" web/e2e`), `docs/superpowers/specs/2026-11-02-fuda-async-finish-design.md` (replace "Open points for the plan" with what was decided), `AGENTS.md` (status line: plan done)
- Test: the e2e flow

- [ ] **Step 1: Update the e2e flow** to expect the dialog to close, the `Finishing ... in the background` toast, then the outcome toast and a row in the job history.
- [ ] **Step 2: Run** `make web-e2e`. Expected: PASS.
- [ ] **Step 3: Update the spec** section 5 with the push hook used (`AgentAttention` with `finished` and `finish_failed` badges) and the decision to keep jobs without pruning.
- [ ] **Step 4: Run** `make ci` and quote the result.
- [ ] **Step 5: Commit** `docs: record async finish decisions`, then push and open a PR (delegated in this repository). Link it on the task with `link_pull_request`.
