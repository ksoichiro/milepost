# fuda close cleanup: closing a task tidies its agent sessions

Refines sections 4.5 and 4.10 of `2026-10-31-fuda-agent-sessions-design.md`.
Where they differ, this document wins.

## 1. Intent

Worktrees are removed only by Merge and finish (and by two failure paths).
Moving a task to Done another way, with `update_task`, the CLI or a drag in
the web UI, leaves its sessions unfinished: the host keeps running, the
worktree and branch stay, the task keeps showing as having a session, the
preview stays, and the logs are never swept (they age from `finished`).

## 2. Behavior

### 2.1 Trigger

A `PATCH /api/v1/tasks/{id}` whose `status` moves the task from a category
that is not finished (`backlog`, `todo`, `in_progress`, `waiting`) to a
finished one (`done`, `canceled`) starts the cleanup. Moving between two
finished statuses, or any other kind of update, does not. Merge and finish
is untouched: it moves the task itself and finishes the sessions in its own
job. Reopening a task does not bring anything back (Continue recreates the
worktree, 4.5).

### 2.2 Confirmation

A session that is `starting`, `running` or `requires_action` has a turn in
progress, and closing the task would cut it off. The request is then
refused with `409` and the detail says so. The caller repeats it with
`stop_sessions: true` to confirm. Sessions that are `idle`, `stopped`,
`failed` or otherwise not working need no confirmation.

The web UI asks with `window.confirm` (its own wording) and repeats the
request with the flag. An agent that gets the 409 should not repeat it by
itself: closing a task is the owner's decision (fuda-workflow skill).

### 2.3 The cleanup

The status change commits first. The cleanup then runs in a goroutine on a
context that does not depend on the request, holding the task lock
(`lockStart`) like a finish job. For each session that is not `finished`:

1. stop the host and wait for it (`stopAndWait`),
2. remove the worktree and, like Merge and finish, delete the local branch
   only when it was merged (`finishSession` with nothing merged now),
3. then one transaction marks the sessions `finished` and adds a comment
   (`RecordAgentFinish` with the task's current status, so the status stays).

A worktree that has uncommitted changes, or whose host did not exit, is
kept. The session still finishes. If the task lock is taken (a start or
finish is running), the cleanup is skipped and logged: the other operation
decides the sessions. If the task was reopened before the cleanup ran, it
is skipped too. The status written with the comment is the one the task has
when the stops are done, so a reopen during the wait is not undone.

The check in 2.2 and the status change are not one transaction. If a turn
begins in between and the request had no `stop_sessions`, the cleanup does
nothing and a comment says so, because finishing marks every session of the
task and cannot spare one. Merge and finish then tidies them.

The cleanup is not a job row. There is nothing to retry or poll for, and
the outcome is told through the task comment.

### 2.4 Telling the owner

- The comment says that the sessions were finished because the task was
  closed. When worktrees were kept it lists their paths (the Agent tab
  shows the same paths to copy).
- When worktrees were kept, a Web Push "Worktree kept: FUDA-1" goes to the
  owner, with the tag `agent-<last session ID>-worktree_kept`, under the
  same preference and quiet hours as the other agent notifications.

## 3. API

`UpdateTaskInput` gets `stop_sessions` (bool, default false). It has no
effect unless the update closes the task. The CLI gets
`fuda task update --stop-sessions`. The MCP `update_task` tool does not get
it: an agent must not confirm for the owner.

## 4. Testing

- Manager: closing check (no sessions, idle session, running session with
  and without the flag, already closed task, status that stays open), the
  cleanup (sessions finished, worktree removed, dirty worktree kept and
  listed in the comment, reopened task skipped).
- Server: `409` for a running session, the flag lets it through, the task
  is `finished` after the cleanup.
- Push: the `worktree_kept` payload.
- Web: the confirm and the repeated request.
