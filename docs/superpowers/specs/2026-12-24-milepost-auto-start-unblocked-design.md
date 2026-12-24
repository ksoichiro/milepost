# milepost auto start of unblocked tasks: not waiting for the next window

Status: decided by the owner on the task on 2026-12-24 (a setting per project,
off by default). Builds on the agent auto start design
(`2026-11-01-fuda-agent-auto-start-design.md`) and the task dependencies design
(`2026-11-07-fuda-task-dependencies-design.md`), which win where this document
is silent.

## 1. Intent

Auto start works inside its windows. When the last open prerequisite of a Todo
task is finished at 10:00 and the window opens at 23:00, a chain of dependent
tasks moves one step per day. A project can now let such a task start right
after its prerequisite is finished, whatever the hour.

This is about the moment a prerequisite is finished. It does not turn auto
start on around the clock: a Todo task whose prerequisites were finished
earlier, or that has none, still waits for the window.

## 2. Behavior

### 2.1 Release

A task is *released* when one of its `blocks` prerequisites moves from an open
status to a `done` or `canceled` one and, right after that change:

- the task's project has both `agent_auto_start` and
  `agent_auto_start_unblocked` on, and auto start is enabled in Preferences,
- the task meets every candidate condition of auto start (auto start design
  3.3, task dependencies 2.2) except "not tried in this period". So a task
  that is not in Todo, has a live session, carries a label that skips auto
  start, or still waits for another prerequisite is not released.

The prerequisite may be in another project. Only the dependent task's project
needs the setting.

Every status change of a task goes through one store function, so the release
is recorded in the same transaction for a status change in the web UI, the API,
the CLI or MCP, for Finish and Merge and finish, and for the gated auto-merge.
Three changes do not release:

- Editing the category of a status, or deleting a status, in Settings. That is
  a change of the workflow, not of a task.
- Deleting the prerequisite or the link.
- A task closed by an MCP client that signed in with OAuth. Such a client may
  not queue an agent, so the dependent task waits for the window.

### 2.2 Start

While no window is active, each scheduler tick (once a minute) starts the next
released task, in the order of the Priority view. The start therefore comes
within about a minute of the change. Everything else is as inside a window:
at most N working sessions with due resumes counted in, one start per tick,
the backend order, the usage limit and sign-in stops, the three failures stop,
the repository check, the base branch and the prompt. When N is reached the
task stays released and starts once a slot is free.

- Inside a window, or during a manual "on", released tasks are ordinary
  candidates. A task that did not get its turn before the window ended is
  still released afterwards.
- During a manual "off" nothing starts. Released tasks start once it ends.
- With auto start disabled in Preferences nothing starts, and disabling it
  forgets the releases.

The time outside the windows is split into periods for "tried" and the stops
of auto start design 3.6. A period runs from the end of the last window, or
midnight if that is later, to the next window or the next midnight.

### 2.3 When a release ends

- A session was auto started on the task after the release. A start undone
  because of the usage limit or a missing sign-in deletes its session, so the
  task can still start on the next backend.
- The start failed ("Auto start failed" comment) or was refused with a
  conflict. The next window tries the task again, as before.
- The task enters Todo from another status. Moving it there by hand is a new
  decision, and it waits for the window.
- The prerequisite is reopened, or the link is removed.
- Either project setting is turned off, or auto start is disabled.

### 2.4 Records

The start has `trigger = schedule` and the actor `milepost-auto-start` like
any auto start. The start comment ends with "Started outside the auto start
hours because its prerequisite ABC-12 was closed." The server log line of the
start has the same ID as `released_by`.

## 3. Storage

- `projects.agent_auto_start_unblocked`, integer, default 0. It is in the
  project JSON of the API, accepted by `POST` and `PATCH /api/v1/projects`, and
  part of export and import. The CLI and MCP have no flag for
  `agent_auto_start` and get none for this one either.
- `auto_start_releases`: `task_id` (primary key), `blocker_id`, `created_at`.
  One row per released task, naming the prerequisite finished last. It survives
  a restart, so a release that waits for a slot is not lost. It is transient
  and not exported.

The setting may be on while `agent_auto_start` is off. It has no effect then.

## 4. How the owner uses it

- **When.** The owner has linked tasks with `blocks` and wants the chain to
  continue during the day, for example after merging the first pull request in
  the morning.
- **Where.** The project's Settings, under "Start agents on Todo tasks
  automatically": the checkbox "Also start a task outside the auto start hours
  when its prerequisite is finished". It saves at once. It can be ticked only
  while the checkbox above it is on.
- **What happens.** The owner closes or merges a prerequisite. Within about a
  minute the dependent Todo task moves to In Progress and has a session. Its
  start comment names the prerequisite.
- **What it does not do.** It does not start Todo tasks that were already
  free to start. It does not override a manual "off" or the limit of agents
  working at once.
- **When done.** Untick it. Sessions already running keep running.

## 5. Testing

Store: release on done and canceled, same and other project, none with a second
open prerequisite, each way a release ends, one release per finish path,
setting saved and exported. Scheduler with a fixed clock outside the window:
start, no start without a release, manual off, waiting for a slot, no retry
after a failure, retry on the next backend, period bounds. Web: the checkbox
and its disabled state.
