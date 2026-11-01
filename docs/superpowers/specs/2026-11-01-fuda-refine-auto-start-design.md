# Refine auto start

Design for starting refine on its own, some minutes after a task was written.
It refines the Refine feature (`2026-10-25-fuda-refine-design.md`), whose
non-goal "no automatic runs" this slice lifts. Where the two differ, this
document wins.

## 1. Intent

A quick note or pasted text should be tidied by the time the owner looks at
it, without the owner remembering to press **Refine**.

Goals:

- A task left alone for a set time is refined by the server.
- The owner decides per project whether this happens.
- An automatic run behaves like a manual one: same Manager, same limits, same
  failure comment with Retry, same notifications.

Non-goals:

- Re-refining a task that was refined before, whatever its outcome.
- Refining on any trigger other than elapsed time (no webhook, no on-create
  hook).
- A separate concurrency limit for automatic runs.

## 2. Decisions (owner)

- The wait starts at the last edit of the title or the body. An edit during
  the wait restarts it. Creation counts as the first edit.
- Default wait: 5 minutes.
- Targets: tasks whose status category is `backlog` and that have no
  refinement row at all. A row in any state (running, succeeded, applied,
  dismissed, failed, interrupted) excludes the task, which also covers tasks
  with open questions waiting or already answered.
- On/off is per project. A project without `repo_path` is never auto
  refined, because the result is not accurate enough without a repository.
- Failures keep the failure comment and the Retry button of manual runs.
- Automatic runs share `max_concurrent` with manual ones.
- Completion toasts and browser notifications are the same as for manual
  runs.
- A tick starts at most a set number of runs (default 1, 1 to 20), oldest
  edit first, so turning the flag on for a project with a long backlog
  does not queue and rewrite everything at once. The limit is set in
  Preferences like the wait. (Added after review.)
- The flag is shown in the web UI (project settings) and so is the wait
  (Preferences, Server section).

## 3. Design

### 3.1 Data

- Migration `00014_refine_auto_start.sql`:
  `ALTER TABLE projects ADD COLUMN refine_auto_start INTEGER NOT NULL DEFAULT 0`.
  Existing and new projects start off (my call: it spends Claude usage, so
  the owner opts in per project).
- `model.Project` and the create/update inputs get `refine_auto_start`
  (bool), next to `refine_auto_apply`. Creating or updating a project with
  the flag on and no `repo_path` is `ErrInvalid` (422). Clearing `repo_path`
  of a project that has the flag on is rejected the same way.
- The wait is a server setting in the `settings` table
  (`refine_auto_start_delay`, stored as a Go duration string), with config
  `[refine] auto_start_delay` and `FUDA_REFINE_AUTO_START_DELAY` as the
  fallback, default `5m`. Precedence is the same as the refine model: stored
  value, then config, then default. It must be positive and at least 1
  minute (my call, to keep the loop interval meaningful).

The per-tick limit is a second server setting, `refine_auto_start_limit`
(integer in `settings`), with config `[refine] auto_start_limit` and
`FUDA_REFINE_AUTO_START_LIMIT` as the fallback, default 1, valid 1 to 20.
Precedence is the same as for the wait.

### 3.2 Candidates

`store.RefineAutoStartCandidates(ctx, before time.Time, limit int)` returns display IDs
of tasks where all hold:

- the project has `refine_auto_start = 1`, a non-empty `repo_path`, and is
  not archived;
- the task's status category is `backlog`;
- no row in `refinements` for the task;
- the latest of: `created_at`, and the `at` of the newest `activity` row
  with field `title` or `body`, is at or before `before`.

`before` is now minus the wait. One query, oldest edit first, at most `limit`
rows. The task row
`updated_at` is not used because status, priority and comments also touch it.

### 3.3 Loop

`refine.AutoStarter` (new file in `internal/refine`) mirrors
`autostart.Scheduler`:

- `Run(ctx, every)` ticks immediately and then every 30 seconds until `ctx`
  ends, started from `internal/cli/server.go` after the refine manager.
- A tick reads the wait, asks the store for candidates and calls
  `Manager.Start(ctx, Actor, id)` for each. `Actor` is `fuda-auto-refine`
  (my call: it matches the existing `fuda-auto-start`; the owner suggested
  `system` unless that clashes with other automatic features).
- It does nothing when refine is unavailable (`ErrUnavailable`).
- `ErrConflict` (a run appeared meanwhile, for example a manual start) and
  `ErrNotFound` are skipped silently. Other errors are logged and the tick
  goes on.
- A started run gets a refinement row at once, so the next tick no longer
  sees the task. No in-memory state is needed, which is why a restart cannot
  double run or lose a task. Runs cut off by a restart are marked
  `interrupted` by the existing startup step, and an interrupted row also
  excludes the task (the owner can Retry).
- Changing the wait or a project flag takes effect on the next tick. No
  wake-up channel is needed.

### 3.4 API and web

- Project create/update (REST, CLI `fuda project`, MCP if it exposes
  `refine_auto_apply`) accept `refine_auto_start`. OpenAPI and
  `web/src/api/schema.d.ts` are regenerated.
- Settings API: the existing refine settings endpoint gets
  `auto_start_delay` (read/write) like the refine model, reporting the
  stored value and the config default.
- Web: a "Refine auto start" toggle in `ProjectSection` next to auto apply,
  disabled with a hint while the project has no repository path. A delay
  field in the Preferences Server section.
- Activity feed and task detail show the actor `fuda-auto-refine` as for
  any actor. No new UI is needed for failures or notifications because they
  hang off the refinement row, not the actor (verify while implementing).

## 4. Tests

- Store: candidate query for each exclusion (flag off, no repo_path,
  archived project, non-backlog status, any refinement row, recent title
  edit, recent body edit, edit then wait elapsed, comment-only update does
  not reset the wait).
- AutoStarter: starts candidates with the actor, skips on `ErrConflict`,
  stops on `ErrUnavailable`, honours `ctx`.
- Project validation: flag on without `repo_path` is 422, clearing the path
  too.
- Config: default, env, invalid and non-positive values.
- Web: toggle disabled without a path, delay saves.
- e2e: not added (needs a real wait and claude); the unit tests use a fake
  clock and fake runner.

## 5. Left to the builder

Column and field naming details, the exact SQL, the settings endpoint shape
(follow the refine model setting), and the hint wording.
