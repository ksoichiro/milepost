# fuda refine: stopping a run

Status: decisions made by the owner on the task on 2026-11-21. Extends the
refine design (`2026-10-25-fuda-refine-design.md`), sections 4.5 to 4.7.

## 1. Intent

A refine run, once started, could only end by itself: it succeeded, failed or
timed out. When the owner saw that the run was not needed after all, there was
nothing to do but wait, and while it ran the task could not start another one
(`ErrConflict` on start). The owner can now stop a run that is running or
still waiting for a free slot.

## 2. Behavior

### 2.1 Which runs

Every running refinement: manual Refine and Retry, automatic refine and the
sign-in retry of automatic refine. A run still waiting for a free slot
(`process_started_at` is null, "Waiting...") stops as well.

### 2.2 What stopping does

The run's own context is cancelled. The CLI process group is killed by the
existing cancel path of the runner (`execBinary` sends `SIGKILL` to the group).
A run waiting for a slot leaves the wait. The run then ends as `failed` with the
new error kind `cancelled` and the comment "Refine was stopped." (no "Refine
failed:" prefix, since the owner asked for it).

A run that is cancelled after the CLI returned a proposal, during the blank
label check, is also recorded as `cancelled`: the owner asked to stop, so no
proposal appears afterwards. A run that already wrote its result before the stop
arrived keeps that result.

The Manager's shutdown path is unchanged: a run cut short by `Close` is still
`interrupted`.

### 2.3 What a stopped run leaves

- The refinement row stays, so automatic refine does not pick the task again
  (`RefineAutoStartCandidates` wants a task with no refinement).
- No push notification: the owner stopped it on purpose.
- The task list's "Refine failed" mark (`refine_failed`) is not set when the
  newest refinement failed with `cancelled`.
- The task detail shows the run as a card headed "Refine stopped" with the
  usual Retry button, which starts a new run on the same Backend.
- No toast in the tab that stopped it.

## 3. API

`POST /api/v1/tasks/{id}/refinements/{rid}/stop` stops the run and waits until
it recorded how it ended, then returns the refinement. `404` when the task or
the refinement does not exist (or the refinement belongs to another task),
`409` when the refinement is not running.

## 4. Web UI

- Task detail header: while a run is in progress, a "Stop" button appears next
  to the disabled "Waiting..." / "Refining... m:ss" button.
- Refine indicator panel: each row gets a stop button (an icon with the label
  "Stop refining <task ID>"), so a run can be stopped without opening the task.
- Neither asks for a confirmation: stopping is cheap and Retry undoes it.
- The running mark on task rows stays display-only.

## 5. Out of scope

Relation scans, inbox sorts and refine analyses run in the server the same
way but have their own screens and states. The CLI and MCP have no command that
starts a refine, so they get no stop either.
