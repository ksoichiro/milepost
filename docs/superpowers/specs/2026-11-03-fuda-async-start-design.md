# fuda async start: Start agent returns at once

Refines section 4.7 of `2026-10-31-fuda-agent-sessions-design.md` and builds
on the job history of `2026-11-02-fuda-async-finish-design.md`. Where they
differ, this document wins.

## 1. Intent

Start agent makes a worktree, copies local files, starts the host and waits
for claude's `system/init`. That wait alone can take up to 30 seconds
(`StartWait`). The dialog stays locked on a spinner the whole time. The owner
should press Start and land in the Agent tab at once, watching the session
come up.

## 2. Goals, non-goals

### Goals

- `POST /api/v1/tasks/{id}/agent-sessions` answers as soon as the request is
  checked and a session row exists. Worktree creation, local file copy, host
  start, the wait for claude and the start comment run on the server.
- A failed start is never lost. It is kept in the job history, written as a
  task comment, and shown through the existing failed session badge and push.
- The Agent tab opens on the new session in state `starting` right after the
  answer.

### Non-goals

- The auto start scheduler stays synchronous. It runs in its own background
  loop, so no one waits for it, and it needs the result of each start: it
  records the session in `last`, marks failures with its own `fail`, and
  starts at most one task at a time. `Manager.Start` stays as it is and the
  scheduler keeps calling it.
- Project chats (`StartChat`) are unchanged. They have no worktree and the
  owner asked only for Start agent.
- No cancel of a starting session beyond what Stop does today. No retry on
  the server. A failed start is retried by the owner pressing Start agent.

## 3. Behavior

### 3.1 Accepting

Everything that is rejected today before any side effect is still checked
before the answer, so the owner sees these errors in the dialog as now:

- a blank prompt or an unknown `permission_mode` (422),
- an unknown task (404), or a task without a repository path or whose path is
  no longer a directory (422),
- a live session on the task, or a start or finish already running on it
  (409),
- agent sessions unavailable (503).

The task lock (`lockStart`) is taken before the answer and released by the
goroutine when it ends. Then, in this order:

1. the session row is created in state `starting` with an empty
   `worktree_path`, `branch` and `base_commit`,
2. a job row of kind `start` is created in state `running`, pointing at the
   session,
3. the answer is `202 Accepted` with `{ session, job }`.

The goroutine runs on a context that does not depend on the request.

### 3.2 Running

The goroutine runs what `Manager.Start` runs after its checks, in the same
order:

1. create the worktree, then store `worktree_path`, `branch` and
   `base_commit` on the session,
2. copy the local files and store their warnings as host events,
3. `launch`: start the host and wait for `system/init`,
4. record the start comment on the task.

`Manager.Start` and `Manager.StartAsync` share these steps. The checking part
and the running part are split the way `prepareFinish` and `runFinish` are,
and `Start` becomes check, create the session, run, return the session.

### 3.3 Outcome

- Success: the job becomes `succeeded`. The existing "Started agent session"
  comment stays.
- Failure at any step: the session becomes `failed` with the reason in
  `state_detail`, the host is stopped and the worktree is removed as
  `failStart` does today (a worktree whose host would not exit is kept and
  named in the detail). The job becomes `failed` with the same reason. A
  comment "Start failed: <reason>" is added to the task. A failure before the
  worktree exists has nothing to remove.
- The server restarting during a start: on startup `running` jobs are failed
  with "interrupted by a server restart", as for finish. A session of such a
  job still in `starting` is failed with the same reason. Its worktree, if
  one was recorded, is kept for the owner and named in the detail, since the
  host may have written into it.

### 3.4 Telling the owner

- History: the `start` jobs appear in the same list as the finish jobs in the
  Agent tab (`GET /api/v1/agent-jobs`). A start row shows the session it
  created and the error when it failed.
- Task comment: "Start failed: <reason>" on failure.
- Session badge: the session is `failed`, so the list badge shows the existing
  failed state and the existing failed push is sent. The job completion calls
  `Store.NotifyAgent` with the session ID, so no new push kind exists.
- Banner: the Agent tab shows the failed session with its reason as today.
  There is no extra banner for a failed start job.

### 3.5 Web UI

- `StartAgentDialog` closes when the `202` arrives, and the app navigates to
  the Agent tab with the new session selected, as `useAgentStart` does today.
  The task refetch before navigating stays, because the new session must be
  in the task for the tab to exist. Errors from the checks still show inside
  the dialog.
- The dialog stays disabled only for the short wait for the `202`.
- While the session is `starting`, the Agent tab shows what it shows today for
  that state. If the session has no worktree yet, anything that reads the
  worktree path must tolerate an empty value (see 5).
- When the job ends, the client refetches the task and its sessions. A failed
  start shows an error toast with the reason, like a failed finish.
- While a start job runs, Merge and finish stays blocked by the live
  `starting` session, and Start agent by the busy states, as now.

## 4. API

### 4.1 Jobs

`agent_jobs.kind` gains `start` (the column already reserves it). The
`request` JSON gains `session_id`, and `AgentJob` gains `session_id` (empty
for finish). `merge` and `status` are empty for a start.

`POST /api/v1/tasks/{id}/agent-sessions` answers `202` with
`{ session, job }`. The `502` answer is gone, because that failure now
arrives in the job. `404`, `409`, `422` and `503` stay.

The OpenAPI file and the web types follow. Only the web UI calls this
endpoint (the CLI and MCP have no start command), so nothing else changes.

## 5. Decided in the plan

- Empty worktree fields: audit every reader of `worktree_path`, `branch` and
  `base_commit` for sessions in `starting` (the session list, the preview,
  worktree listing and sweeps, the merge and finish candidates) and make each
  tolerate empty values. Add an `UpdateAgentSession` field set for the three
  columns.
- Interrupted starts: where the startup sweep fails the `starting` sessions
  of interrupted jobs, and how it names a recorded worktree.
- Failure notification: whether `failStart` already reaches `NotifyAgent`, or
  the job completion has to call it.

## 6. Testing

- Store: a job of kind `start` with its `session_id`, the session update of
  the worktree fields, the startup sweep of an interrupted start.
- Manager: the checks fail before any session or job row, a successful start
  ends `succeeded` with a running session, a worktree failure, a host failure
  and an init timeout each end `failed` with the comment and no leftover
  worktree, the lock is held until the goroutine ends and released after, the
  scheduler's `Start` still returns the session synchronously.
- Server: `202` with `{ session, job }`, `404`, `409`, `422` and `503`
  unchanged.
- Web: the dialog closes on `202`, the app lands on the Agent tab with the
  `starting` session, and a failed job shows the toast.
- e2e: start an agent with the fake host and see the tab open on `starting`,
  then `running`.
