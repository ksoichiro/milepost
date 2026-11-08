# Agent merge only

Design for merging the pull requests of a task's agent sessions without
finishing the sessions. It extends "Merge and finish" in agent sessions
(`2026-10-31-fuda-agent-sessions-design.md`, section 4.10). Where the two
differ, this document wins. "Merge and finish" has since become asynchronous
(`2026-11-02-fuda-async-finish-design.md`), and that document owns how a failed
finish is shown. Merge only stays synchronous and keeps its own failure
display, described below.

## 1. Intent

"Merge and finish" merges the selected pull requests, moves the task, stops the
hosts, removes the worktrees and finishes the sessions in one step. The owner
sometimes wants to merge, deploy, check the result in production, and only then
finish the task. Merging on GitHub works, but it takes the owner out of fuda.

Goals:

- Merge the selected pull requests from fuda and leave everything else alone:
  sessions, worktrees and the task status.
- Finish later with the existing buttons.

Non-goals:

- Moving the task or stopping anything as part of a merge.
- A new way to finish. After a merge only, "Merge and finish" finishes with the
  pull requests that are still open, and "Finish without merging" (offered when
  no open pull request is left) finishes with none. No dedicated operation.

## 2. Decisions

These were settled by the owner on the task.

- After a merge only, the sessions and their worktrees stay as they are.
- The task status stays as it is.
- The action is a separate "Merge" button in the Agent toolbar, next to
  "Merge and finish". If the toolbar runs out of room, move it into the Merge
  and finish dialog and relabel it so it does not read as finishing (builder's
  call, decided while building).

## 3. Design

### 3.1 Manager

`Manager.Merge(ctx, actor, id, merge)` merges the given pull request URLs. The
checks and the merge loop are the ones `Finish` uses (4.10), moved into a helper
both call. `Finish` behaves as before. Rules:

- Each URL must be one of the finish candidates and mergeable, else
  `store.ErrInvalid`. An already merged session pull request is counted as
  merged and skipped, so a retry after a partial failure works.
- `merge` must not be empty (`store.ErrInvalid`): unlike Finish, there is nothing
  else to do.
- It takes the same per-task lock as Finish and Start, so a merge cannot overlap
  a finish.
- From the first merge on, a client leaving does not cancel it.
- After the merges (and after a failed one, for those already merged) it
  restarts the watch of the other agent pull requests in the project.
- A failed merge is `ErrMergeFailed` inside a `*FinishError` listing the pull
  requests merged before it. If some were merged, a comment on the task names
  them and the one that failed.
- On success it adds a comment "Merged <urls> from agent sessions." and returns
  the task and the merged URLs. The sessions, worktrees and status are not
  touched.

### 3.2 API

`POST /api/v1/tasks/{id}/merge`, body `{"merge": [urls]}`, answer
`{"task": ..., "merged": [urls]}`. It is gated like finish (`finish_available`,
the token). The call is synchronous and creates no job. Errors:

- 422 for a bad URL or an empty list, and 409 when a start or finish is
  running. These follow finish.
- 502 with `merged` when a merge fails, and 500 with `merged` when pull
  requests were merged but the merge could not be recorded on the task. These
  two belong to this endpoint only. Finish no longer answers them, because its
  failures arrive in the job (`2026-11-02-fuda-async-finish-design.md`).

The handler asks for the merged pull requests' state to be checked soon, like
finish does, also when it failed after merging some. The OpenAPI file is
regenerated.

### 3.3 Web UI

- `AgentToolbar` shows "Merge" before "Merge and finish", under the same
  condition (a session that is not finished, `finish_available`, online).
- It opens `MergeDialog`, laid out like `FinishDialog` without the status select
  (the two differ in how a failure is shown, see below): the open pull requests
  as checkboxes (every mergeable one selected, the others disabled with their
  reason), a "Merge" button, and the result "Merged N pull requests. The agent
  sessions are kept." The button is disabled while nothing is selected. With no
  open pull request the dialog says so.
- A failed merge stays in the dialog: it shows the error and "Already merged:
  ...". This differs from "Merge and finish". `FinishDialog` closes when the
  job is accepted, and a failed finish shows as a failed job (banner, history,
  toast and task comment), see `2026-11-02-fuda-async-finish-design.md`.
- After a merge the task, its pull requests and the finish candidates are
  refetched, so "Finish without merging" appears when nothing is left to merge.

### 3.4 Surfaces

- CLI and MCP: none. The Agent tab is the owner's surface, as for finish.

## 4. Tests

- Manager: merges the selected pull requests and leaves sessions, worktrees and
  status alone; rejects an empty list, an unknown URL and an unmergeable one
  before merging anything; skips an already merged one; a failed second merge
  reports the first as merged, comments, and restarts sibling watches; refuses
  while a finish holds the lock.
- API: success, 422, 409, 502 with `merged`, unavailable without the token.
- Web: `MergeDialog` selects mergeable pull requests, sends them, shows the
  result and the failure with "Already merged"; the toolbar shows the button.

## 5. Left to the builder

- The helper's name and exact shape.
- Comment wording.
- Whether the toolbar needs the dialog placement fallback in 2.
