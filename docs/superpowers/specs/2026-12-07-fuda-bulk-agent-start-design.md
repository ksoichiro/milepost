# Bulk agent start design

The AI search of the Tasks view (`2026-12-06-fuda-ai-search-design.md`) can
narrow the list to "tasks an agent can take". Starting an agent on each of them
means `Shift+A` and a dialog per task. This design adds "Start agents" to the
bulk edit bar, so the checked tasks start together after one confirmation. It
works on any checked rows, not only AI search results.

Out of scope: a waiting queue for the tasks that do not fit under the limit, a
per-task prompt edit, and a "Branch from" choice (see Behavior).

## How the owner uses it

When: after filtering or AI searching the task list, to hand several tasks to
agents at once instead of opening one dialog per task.

Where: the Tasks list of a project, on the desktop and in the phone PWA.

Steps:

1. Tick two or more rows (checkbox, `x`, Shift+click). The bulk edit bar
   appears over the list.
2. Press "Start agents" in the bar, or `Shift+A` on the desktop. With fewer
   than two rows ticked `Shift+A` still starts one agent on the current row, as
   before.
3. The "Start agents" dialog lists the tasks. Choose Backend, Model, Effort and
   Mode once, for all of them. The prompt of each task is built from the
   project's Launch template and the instructions of its work kinds, the same
   way auto start builds it. It cannot be edited per task.
4. The dialog tells how many agents can start. "At most N agents working at
   once" in Preferences (Agent auto start) is the limit, and the free slots are
   N minus the sessions starting or running now. When fewer slots are free than
   tasks are ticked, the dialog says "K of M tasks will start" and names the
   tasks that will not. The first K in list order start.
5. When a ticked task is waiting on someone else, the dialog says how many and
   that starting them moves them to in progress. Pressing "Start K agents" is
   the confirmation for that too.
6. "Start K agents" sends one start per task. The list stays where it is. A
   toast names every task that failed or was left out. A task that has a live
   session already fails with a conflict and is named, and the others still
   start. The started tasks are unticked, and the tasks that did not start stay
   ticked so the owner can retry or change them.

What it does not do: it does not queue the tasks left out. Auto start picks one
of them up later only when the task is in a todo status, its project has auto
start on and the time is inside a window, so the toast does not promise that.
It does not pick a base branch: each agent starts from the project's default
branch (the auto start rule of branching from an open prerequisite applies only
to the scheduler).

What to do when done: open a task's Agent tab to follow its session, or watch
the badges on the list rows.

## Behavior

All in the web UI. The server and the API do not change: each start is the
existing `POST /api/v1/tasks/{id}/agent-sessions`.

- Free slots: `agent_auto_start_status.max_working - working` from the
  settings, read again when the dialog opens. Never below 0. The sessions of a
  manual start count, because `working` is every starting or running task
  session. Sessions that start between the read and the sends may exceed the
  limit by a few: the limit is advisory for manual starts, as before.
- The bar button and `Shift+A` are blocked by the same reasons as a single start
  (offline, agent sessions unavailable, no repository path) with the same
  message as a toast.
- Choices (backend, model, effort, mode) resolve and are remembered the same
  way as in `StartAgentDialog`: both share one hook.
- The sends run one after another in list order, so the first K tasks are the
  ones that start and the order of the sessions follows the list.
- Failures are reported as "Could not start N of M tasks: ID (reason), ...".
  Tasks left out by the limit are reported as "Not started, no free slot: ID,
  ...". When the limit left none free, nothing is sent and only the second
  message appears.

## Tests

- Dialog: lists tasks, shows "K of M" and the left-out names, counts waiting
  tasks, builds each prompt from the template and work kinds, sends one start
  per task with the chosen choices, names failures and keeps them ticked.
- List: "Start agents" shows in the bar and `Shift+A` with two ticked rows opens
  the dialog, with one ticked row it opens the single dialog.
- Existing `StartAgentDialog` tests keep passing after the shared hook.
