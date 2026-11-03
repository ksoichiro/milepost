# Async start Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make Start agent answer `202` once the request is checked and a session row exists, and run the worktree, host start and wait for claude in the background as a `start` job.

**Architecture:** `Manager.Start` is split into a checking part (`prepareStart`, which takes the task lock) and its running steps. A new `Manager.StartAsync` creates the `starting` session with empty worktree fields and a `start` job, then a goroutine fills the worktree fields and launches the host. `Manager.Start` stays synchronous for the auto start scheduler. The web client closes the dialog on `202` and goes to the Agent tab at once.

**Tech Stack:** Go 1.26, SQLite (goose), Huma v2, React 19 + TypeScript, TanStack Query.

**Spec:** `docs/superpowers/specs/2026-11-03-fuda-async-start-design.md` (refines section 4.7 of `2026-10-31-fuda-agent-sessions-design.md`, builds on `2026-11-02-fuda-async-finish-design.md`)

## Global Constraints

- `POST /api/v1/tasks/{id}/agent-sessions` answers `202` with `{ session, job }`. `404`, `409`, `422` and `503` still come before the answer. The `502` answer is removed.
- Job `kind` is `start`. The job request JSON gains `session_id`, and `model.AgentJob` gains `SessionID` (`json:"session_id"`, empty for finish).
- The task lock (`lockStart`) is taken before the answer and released when the goroutine ends.
- Failure comment on the task: `Start failed: <reason>`. Failure toast in the web client shows the job's error.
- `Manager.Start` and the auto start scheduler stay synchronous and unchanged in behavior. Project chats (`StartChat`) are unchanged.
- No new migration: `agent_jobs.kind` is free text and `request` is JSON.
- Business rules live in `internal/store` and `internal/agent`, handlers only map. Test first. Commits are Conventional Commits in English, one per task, and never mention fuda task IDs. Files end with a newline.
- Run `make ci` before the final claim and quote the result. `make web-e2e` for Task 4.

## Review Focus

- A second Start agent, or a Merge and finish, while the start goroutine runs gets `409` until it ends (Task 2).
- A start whose worktree creation fails ends with a `failed` session, a `failed` job and the comment, and leaves no worktree (Task 2).
- A session in `starting` with empty worktree fields does not break the session list, the task detail, the changes endpoint or the finish candidates (Task 2).
- The server restarts mid-start: the job becomes `failed` ("interrupted by a server restart") and the existing sweep fails the `starting` session once its host is gone (Task 2).
- The web client treats only `finish` jobs as "a finish is running" and as the finish-failed banner, so a running or failed start job does not show finish messages (Task 4).

---

### Task 1: Start job in the store

**Files:**
- Modify: `internal/model/agent_job.go`, `internal/store/agent_job.go`
- Test: `internal/store/agent_job_test.go`

**Interfaces:**
- Produces: `model.AgentJobStart = "start"`, `model.AgentJob.SessionID string`, `(*Store).CreateStartJob(ctx context.Context, actor string, id model.DisplayID, sessionID string) (*model.AgentJob, error)`.
- `CompleteAgentJob(ctx, jobID, nil, nil, reason)` completes a start job as it does a finish job.

- [ ] **Step 1: Write the failing test** `TestCreateStartJob` in `internal/store/agent_job_test.go`: create a task and session as the neighboring tests do, call `CreateStartJob`, and assert `Kind == model.AgentJobStart`, `State == model.AgentJobRunning`, `SessionID` equals the session, `Merge` is `[]` and `Status` is empty. Re-read it with `GetAgentJob` and `ListAgentJobs` (filter by task) and assert `SessionID` survives. Add `TestCompleteStartJobFailed`: complete it with `"boom"` and assert state `failed`, `Error == "boom"`, `Merged == []`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'StartJob' -count=1`. Expected: FAIL, `CreateStartJob` undefined.
- [ ] **Step 3: Implement.** Add the constant and field in `model/agent_job.go`. In `store/agent_job.go` add `SessionID string \`json:"session_id"\`` to `agentJobRequest`, set `j.SessionID` in `scanAgentJob`, move the body of `CreateAgentJob` into an unexported `createAgentJob(ctx, actor, id, kind string, req agentJobRequest)` and make `CreateAgentJob` and `CreateStartJob` call it.
- [ ] **Step 4: Run** the same command plus `go test ./internal/store -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): record start jobs`.

---

### Task 2: Manager.StartAsync

**Files:**
- Modify: `internal/agent/manager.go` (around `Start`, lines 270-345)
- Test: `internal/agent/start_job_test.go` (new, same package style as `finish_job_test.go`, using `newStartEnv` from `manager_test.go`)

**Interfaces:**
- Consumes: `Store.CreateStartJob`, `Store.CompleteAgentJob`, `Store.CreateAgentSession`, `Store.UpdateAgentSession` (`AgentSessionUpdate` already has `WorktreePath`, `Branch`, `BaseCommit`), `Manager.launch`, `Manager.failStart`, `Manager.removeWorktree`.
- Produces: `type StartAccepted struct { Session *model.AgentSession \`json:"session"\`; Job *model.AgentJob \`json:"job"\` }` and `(*Manager).StartAsync(ctx context.Context, actor string, id model.DisplayID, in StartInput) (*StartAccepted, error)`. `Start`'s signature and behavior do not change.

- [ ] **Step 1: Write the failing tests** in `start_job_test.go`:
  - `TestStartAsyncReturnsBeforeHostIsUp`: with a spawner that blocks until released, `StartAsync` returns a session in state `starting` with empty `WorktreePath` and a `running` job of kind `start` whose `SessionID` matches. After release, wait until the job is `succeeded`, then assert the session has a non-empty `WorktreePath`, `Branch`, `BaseCommit`, and the task has the "Started agent session" comment.
  - `TestStartAsyncLocksTask`: while blocked, a second `StartAsync`, `StartFinish` and `Start` each return `store.ErrConflict`. After the job ends the lock is free (a new `StartAsync` is not `ErrConflict`; use a finished first session).
  - `TestStartAsyncChecksBeforeAnyRow`: a blank prompt and a bad `PermissionMode` return `store.ErrInvalid`, an unknown task `store.ErrNotFound`, and no session or job row exists afterwards (`ListAgentJobs` empty, task has no sessions).
  - `TestStartAsyncWorktreeFailure`: with a worktree creator that fails, the job ends `failed` with the reason, the session is `failed` with the same `StateDetail`, the task has a comment starting `Start failed: `, and no worktree path is recorded.
  - `TestStartAsyncHostFailure`: a spawner that exits before `system/init` ends the job `failed`, the session `failed`, the worktree removed, the comment present.
  - `TestStartKeepsSynchronousContract`: the existing `Start` still returns the running session and a failure still wraps `agent.ErrStartFailed` (the existing manager tests cover this and must still pass).
- [ ] **Step 2: Run** `go test ./internal/agent -run 'StartAsync' -count=1`. Expected: FAIL, `StartAsync` undefined.
- [ ] **Step 3: Refactor `Start`.** Extract the checks (blank prompt, permission mode, `AgentStartableTask`, repository directory, `lockStart`, live session check, spawner present) into `prepareStart(ctx, id, in) (d *model.TaskDetail, p *model.Project, repo string, unlock func(), err error)`. The caller holds the lock and must call `unlock`. `Start` calls it and then runs its existing body unchanged. Use the exact types `AgentStartableTask` returns.
- [ ] **Step 4: Implement `StartAsync`.** After `prepareStart`, on a context from `context.WithoutCancel(ctx)`: `CreateAgentSession` with empty worktree fields (same other fields as `Start`), then `CreateStartJob`. If either fails, call `unlock` and return the error (a session created before a failing job is marked `failed` with that reason). Return `&StartAccepted{Session, Job}` and run `runStartJob` in a goroutine that defers `unlock`.
- [ ] **Step 5: Implement `runStartJob(bg, actor, id, in, p, repo, a, job)`.** Steps: `Worktrees.Create` (on error mark the session `failed` with the reason via `UpdateAgentSession`, no worktree to remove), then `UpdateAgentSession` with the three worktree fields (on error `removeWorktree` and fail the session), then `CopyLocalFiles` and `appendWarnings`, then `launch(bg, a.ID, repo, &wt)` (it already fails the session and removes the worktree), then `RecordAgentStart` with the same comment text as `Start`. To keep one copy of the tail (warnings, launch, comment) share it with `Start` through an unexported helper rather than duplicating it. On any failure: add the comment `Start failed: <reason>` with `AddComment`, then `CompleteAgentJob(bg, job.ID, nil, nil, reason)`. On success `CompleteAgentJob(bg, job.ID, nil, nil, "")`. The `failed` session state change already raises the existing attention notification, so no extra `NotifyAgent` call is needed.
- [ ] **Step 6: Run** `go test -race ./internal/agent ./internal/store -count=1`. Expected: PASS, including the unchanged `Start` tests and the auto start tests in `internal/autostart`.
- [ ] **Step 7: Check readers of empty worktree fields.** Add `TestSessionWithoutWorktreeIsReadable` (same file): with a spawner that blocks, call `StartAsync` and, while it is blocked, call `Manager.Session`, `GetTask` (agent_sessions), `Manager.Changes` for the session and `FinishCandidates` for the task. Assert no error other than the documented ones and no panic. Fix any reader that fails, the way chats (which also have no worktree) are handled.
- [ ] **Step 8: Run** `go test -race ./... -count=1` and `make lint`. Expected: PASS.
- [ ] **Step 9: Commit** `feat(agent): start agent sessions in the background`.

---

### Task 3: HTTP API and OpenAPI

**Files:**
- Modify: `internal/server/api_agent.go` (the `start-agent-session` operation, lines ~290-320, and `agentSessionOutput` use), `internal/cli/server.go` only if the startup message needs no change (it does not: `FailRunningAgentJobs` already fails every `running` job)
- Modify: `web/openapi.json`, `web/src/api/schema.d.ts` (generated)
- Test: `internal/server/api_agent_test.go`

**Interfaces:**
- Consumes: `Manager.StartAsync`, `agent.StartAccepted`.
- Produces: `POST /api/v1/tasks/{id}/agent-sessions` → `202` with `agent.StartAccepted`.

- [ ] **Step 1: Update the failing tests.** In `api_agent_test.go` change the existing start test to expect `202` and a body with `session.state == "starting"` and `job.kind == "start"`. Add `TestStartAgentSessionConflict` (a second POST while the first goroutine is blocked is `409`), keep the `422` blank prompt and `404` unknown task tests, and add `TestStartAgentFailureArrivesInJob`: with a failing spawner, the POST is `202` and `GET /api/v1/agent-jobs/{job id}` ends `failed` with the reason.
- [ ] **Step 2: Run** `go test ./internal/server -run 'StartAgent' -count=1`. Expected: FAIL (`200` vs `202`).
- [ ] **Step 3: Implement.** Add `type startAcceptedOutput struct{ Body *agent.StartAccepted; Status int }`-style output as the finish operation does (copy its `202` mechanism: `DefaultStatus: http.StatusAccepted`). Call `m.StartAsync`, map errors with `mapErr` and drop the `ErrStartFailed` branch and the `Errors: []int{502}` entry. Update the operation `Description` to say it answers once the request is accepted and the result arrives in the job.
- [ ] **Step 4: Regenerate** with `make openapi`. Expected: `web/openapi.json` and `web/src/api/schema.d.ts` change.
- [ ] **Step 5: Run** `go test -race ./internal/server -count=1`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(server): answer 202 when starting an agent session`.

---

### Task 4: Web client and e2e

**Files:**
- Modify: `web/src/api/mutations.ts` (`useStartAgent`), `web/src/api/queries.ts` (`useRunningFinish`), `web/src/features/agent/StartAgentDialog.tsx`, `web/src/features/agent/useAgentStart.tsx`, `web/src/features/agent/useFinishJobWatch.ts`, `web/src/features/agent/FinishFailedBanner.tsx`, `web/src/features/agent/AgentJobs.tsx`, `web/src/test/handlers.ts`
- Test: `web/src/features/agent/StartAgentDialog.test.tsx`, `useFinishJobWatch.test.tsx`, `FinishFailedBanner.test.tsx`, `AgentJobs.test.tsx`, `useAgentStart` tests (existing files for each), `web/e2e/agent.spec.ts`

**Interfaces:**
- Consumes: `POST /api/v1/tasks/{id}/agent-sessions` → `202 { session, job }` (generated types in `schema.d.ts`).
- Produces: `useStartAgent()` resolves to `{ session, job }`. `StartAgentDialog`'s `onStarted(session: AgentSession)` is still called with the session.

- [ ] **Step 1: Write the failing tests.**
  - `StartAgentDialog.test.tsx`: the mock handler answers `202 { session, job }`, and the dialog calls `onStarted` with `session` (update the existing success test and its handler in `handlers.ts`).
  - `useFinishJobWatch.test.tsx`: a `start` job seen `running` then `failed` raises an error toast with the job's error and does not say "Finish failed". A start job that succeeds raises no toast. A finish job behaves as before.
  - `FinishFailedBanner.test.tsx`: a failed `start` job as the newest job shows no banner.
  - `useRunningFinish` (in the `queries` or toolbar test file that covers it): a `running` start job returns `false`.
  - `AgentJobs.test.tsx`: a start job row shows the kind `start` and its error, and the details summary reads "Job history" (rename from "Finish history", update the existing assertion).
- [ ] **Step 2: Run** `pnpm --dir web test --run`. Expected: the new and updated tests FAIL.
- [ ] **Step 3: Implement.**
  - `useStartAgent` keeps its body (it now gets the `202` body) and `settleAgent` still invalidates the task.
  - `StartAgentDialog.submit`: `onSuccess: (accepted) => onStarted(accepted.session)`. The pending state lasts only until the `202`.
  - `useAgentStart.started` is unchanged in flow (refetch the task, then navigate to `tab: "agent"` with the new `session`).
  - `useRunningFinish`: `job.kind === "finish" && job.state === "running"`.
  - `FinishFailedBanner`: use the newest job with `kind === "finish"`.
  - `useFinishJobWatch.outcome(job)`: for `kind === "start"` toast an error with `job.error` (or `"Start failed"` when empty) on failure and nothing on success. Finish keeps its messages.
  - `AgentJobs`: summary text `Job history`, no other change (the row already shows kind, state and error).
- [ ] **Step 4: Run** `pnpm --dir web test --run` and `make web-lint`. Expected: PASS.
- [ ] **Step 5: e2e.** In `web/e2e/agent.spec.ts` add `starting then running`: press Start in the dialog and assert the dialog closes and the Agent tab shows the new session before the stub claude is ready (use the stub's delay switch if `stub-claude.sh` has one, otherwise add a `STUB-SLOW-INIT` prompt that sleeps before `system/init`), then assert the session reaches running. Existing `startAgent` helper tests must still pass.
- [ ] **Step 6: Run** `make web-e2e`. Expected: PASS.
- [ ] **Step 7: Commit** `feat(web): go to the agent tab as soon as a start is accepted`.

---

### Task 5: Docs and final check

**Files:**
- Modify: `AGENTS.md` (Status section), `docs/superpowers/specs/2026-11-02-fuda-async-finish-design.md` (non-goal "Starting an agent stays synchronous" gets a note pointing to the new spec)

- [ ] **Step 1: Edit.** Add to the AGENTS.md Status list a paragraph: Start agent answering at once and running in the background as a `start` job (the scheduler still synchronous) is built from the new spec and plan. In the async finish spec's non-goals add one sentence: "Superseded: see `2026-11-03-fuda-async-start-design.md`."
- [ ] **Step 2: Run** `make ci`. Expected: all green. Quote the result.
- [ ] **Step 3: Commit** `docs: record async start`.
