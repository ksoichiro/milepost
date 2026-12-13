# fuda async finish: Merge and finish returns at once

Refines section 4.10 of `2026-10-31-fuda-agent-sessions-design.md`. Where
they differ, this document wins.

## 1. Intent

Merge and finish takes several seconds, often more than ten: each `gh pr
merge`, then each live host is stopped and the server waits for it to
exit (up to the stop grace, 15 seconds by default), then worktrees are
removed. The dialog stays locked on a spinner until all of it is done.
The owner should be able to press the button and get on with something
else.

## 2. Goals, non-goals

### Goals

- `POST /api/v1/tasks/{id}/finish` answers as soon as the request is
  checked and accepted. Everything after that runs on the server.
- The whole of finish is asynchronous: merging, the status change, stopping
  hosts, removing worktrees and the comment. Each of them either waits on
  something outside the process or does not need the client.
- The outcome is never lost. It is kept in a history of background jobs,
  written as a task comment, shown on the task and pushed to the owner.
- While a finish runs, Merge and finish and Start agent are disabled for
  the task.

### Non-goals

- Starting an agent stays synchronous. It will reuse the job history built
  here in a later change (see `2026-11-03-fuda-async-start-design.md`).
- No retry on the server and no queue across tasks. A job that failed is
  retried by the owner pressing Merge and finish again.
- No cancel of a running job.

## 3. Behavior

### 3.1 Accepting

Everything that can be rejected today without side effects is still
checked before the answer, so the owner sees these errors in the dialog
as now:

- an unknown task (404),
- an unknown `status`, or a PR that is not a finish candidate or cannot be
  merged (422),
- an agent session being started, finished or already being finished on
  the task (409).

The task lock (`lockStart`) is taken before the answer and released by the
job when it ends, so a second finish or a Start agent gets 409 for the
whole run. Then a job row is created in state `running` and the answer is
`202 Accepted` with the job (4.1). The job runs in a goroutine on a
context that does not depend on the request.

### 3.2 Running

The job runs the steps of 4.10 unchanged and in the same order: merges,
status, hosts and worktrees, the comment. `Manager.Finish` keeps its
logic. It is split in two: a checking part that returns the plan, and a
running part that returns the `FinishResult` or a `*FinishError`. The
running part is what the goroutine calls.

On the way, `Manager.Notify` fires for the task's sessions as before, so
the Agent tab and the list badge follow without new plumbing.

### 3.3 Outcome

- Success: the job becomes `succeeded` with the merged URLs and the
  worktrees that were kept. The existing "Finished with agent sessions"
  comment stays.
- Failure: the job becomes `failed` with the error text and the URLs merged
  before it. A failed merge or a failed status update leaves the same
  state on the task as today (a comment naming the PRs merged so far when
  at least one was merged).
- The server restarting during a job: on startup every `running` job is
  marked `failed` with the error "interrupted by a server restart", and the
  task lock disappears with the process. Merging again is safe, because a
  PR that is merged already counts as merged (4.10).

### 3.4 Telling the owner

- History: `GET /api/v1/agent-jobs` (4.1). Preferences gets no new section.
  The history is a list in the task detail's Agent tab, newest first, each
  row with the kind, state, time, the merged PRs and the error. A row also
  lists the worktrees that were kept, each with a Copy button.
- Task comment: on failure a comment says what failed and which PRs were
  merged. Success keeps the comment of today.
- Banner: the Agent tab shows a banner with the error and a "Merge and
  finish" button while the newest job of the task failed and nothing has
  run on the task since. Pressing it opens the dialog.
- Push: the Web Push sender gets one notification, "Finish failed", with
  the task ID in the title like the existing ones. It follows the same
  preference, quiet hours and tag rules (`agent-notifications` design 3.3),
  with the tag `agent-<job ID>-finish_failed`. A success sends no push: the
  owner starts a finish by hand, and the toast in the tab that started it
  already says it is done. A failure keeps its push because the tab may be
  closed by then. One exception: a success that left worktrees behind sends
  a `worktree_kept` push, as close cleanup does, and the task comment lists
  the kept paths and the toast turns into a warning that counts them. The
  tab may be closed, and a kept worktree needs a manual cleanup.
- The list badge needs no change. A failed finish leaves the sessions
  unfinished, so their own badge still shows.

### 3.5 Web UI

- `FinishDialog` closes when the `202` arrives and a toast says "Finishing
  FUDA-1 in the background". A candidate or status error still shows inside
  the dialog.
- While the task has a `running` job, the toolbar shows Merge and finish
  and Start agent disabled, with the title "A finish is running on this
  task", and `Shift+A` shows that as a toast (like 4.9). The state comes
  from the task's jobs (`GET /api/v1/agent-jobs?task=<id>`), where the client
  derives the running one. The same query feeds the history and the banner.
  It is polled every 2 seconds while a job runs, once on load otherwise.
- When the job ends, the client refetches the task, its sessions and the
  job list, and shows a toast with the outcome: "Finished FUDA-1, merged
  N pull requests" or the error.

## 4. API

### 4.1 Jobs

`agent_jobs` table (a goose migration):

| column | meaning |
|---|---|
| `id` | ULID |
| `task_id` | the task |
| `kind` | `finish` (`start` is reserved) |
| `state` | `running`, `succeeded`, `failed` |
| `actor` | the `X-Milepost-Actor` of the request |
| `request` | JSON: `merge` URLs and `status` |
| `result` | JSON: `merged`, `kept_worktrees`, `error` |
| `created_at`, `finished_at` | timestamps |

`POST /api/v1/tasks/{id}/finish` answers `202` with the job. The `502` and
`500` answers of today are gone, because those failures now arrive in the
job. `422` and `409` stay.

`GET /api/v1/agent-jobs?task=<display ID>&state=<state>&limit=<n>` lists
jobs newest first. `GET /api/v1/agent-jobs/{id}` returns one. Both work
whether or not agent sessions can be started, like the task list's
`agent_state`.

The OpenAPI file and the web types follow. Only the web UI calls the finish
endpoint today (the CLI and MCP have no finish command), so nothing else
needs to wait for a job.

## 5. Decided in the plan

- Push hook: a failed job calls `Store.NotifyAgent` with an
  `AgentAttention` whose badge is `finish_failed` and whose `SessionID` is
  the job ID, so the tag is `agent-<job ID>-finish_failed`, and the existing
  preference, quiet hours and tag rules apply unchanged. A succeeded job
  does not notify.
- Retention: finished jobs are kept without pruning, since the rows are
  small. Pruning is decided when the list grows.

## 6. Testing

- Store: job create, finish, list filters, and the startup sweep of
  `running` jobs.
- Manager: the plan checks (unknown status, not a candidate, conflict)
  fail before any merge or job row, a successful run ends `succeeded` with
  the result, a failed merge ends `failed` with the merged URLs, the lock
  is held until the job ends and released after.
- Server: `202` with the job, `422` and `409` unchanged, the list endpoint.
- Web: the dialog closes on `202`, the toolbar buttons are disabled while a
  job runs, the banner shows for a failed job and the toast for each end.
- e2e: finish a task with a fake `gh` and see the toast and the history row.
