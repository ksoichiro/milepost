# fuda agent auto start: starting agents on ready tasks at set hours

Status: decisions made by the owner on the task and in conversation on
2026-11-01. Builds on the agent sessions design
(`2026-10-31-fuda-agent-sessions-design.md`, 4.7 Start and 4.9 Start
dialog) and the agent notifications design
(`2026-10-31-fuda-agent-notifications-design.md`), which win where this
document is silent.

## 1. Intent

The owner triages in the morning and moves the tasks an agent can take
on to a `todo` status (the play-mark dot, web design). Today each of
those still needs a "Start agent" click, so nothing happens while the
owner sleeps or is away. This lets the server start agents on `todo`
tasks by itself during hours the owner sets, a few at a time, so that by
the morning there are pull requests to review or agents waiting with
"Your turn".

## 2. Goals, non-goals, anti-goals

### Goals

- A server-side scheduler that, inside the configured time windows,
  starts agent sessions on `todo` tasks of the chosen projects, keeping
  at most N agents working at once.
- Windows per weekday, several per day if wanted. The owner's example:
  every day 01:00 to 06:00 (asleep) and weekdays 10:00 to 18:00 (at
  work), which is two windows, one with all seven days and one with
  Monday to Friday.
- The prompt template, model, effort and permission mode of those starts
  are server settings, edited in Preferences.
- An auto start is told apart from a manual one in the task's activity.
- After a usage limit rejection, no more auto starts until the window
  ends.

### Non-goals

- Web Push. The existing browser notification ("Notify when an agent
  needs you") covers auto-started sessions as it does manual ones, while
  some fuda tab is open. A notification that reaches a phone with every
  tab closed, and a preference for receiving it at night, belong to the
  Web Push task (the owner's request is recorded there).
- Resuming a session after its usage limit resets. That is a separate
  task. Here a rate limit only stops further starts.
- Answering approvals or questions automatically. A session that waits
  for the owner waits until the morning.
- Starting tasks in other categories (`backlog`, `waiting`), or
  continuing existing sessions.
- Setting this from the CLI or MCP.

### Anti-goals

- Starting the same task again and again in one window because its start
  keeps failing.
- Starting more agents after the account hit its usage limit.
- An auto start that cannot be told apart from the owner's own start.

## 3. Behavior

### 3.1 Windows

A window is a set of weekdays, a start time and an end time, in the
server's local time zone (the MacBook's). The start is inclusive, the
end exclusive. An end at or before the start means the window runs past
midnight, and it belongs to the weekday it starts on: "Fri 23:00 to
05:00" runs from Friday 23:00 to Saturday 05:00. A window occurrence is
one concrete run of a window (Friday 2026-11-06 23:00 to Saturday 05:00).
Windows may overlap. Occurrences that overlap or touch are merged into
one active period (Mon 01:00 to 06:00 and Mon 03:00 to 08:00 make one
period from 01:00 to 08:00). Everything below that says "occurrence"
means such a merged period: the scheduler is active inside it, "tried"
(3.5) and the stops (3.6) last until it ends, and the status line shows
its end. Windows that cover every hour of every day make one period over
the days the scheduler looks at (yesterday to a week ahead), so its start
moves at each midnight and "tried" lasts a day there.

Outside every window the scheduler starts nothing, except a task whose
prerequisite was just finished in a project that asks for it
(`2026-12-24-milepost-auto-start-unblocked-design.md`). Sessions already
running keep running; nothing is stopped when a window ends.

### 3.2 What is working, and the limit N

A session counts towards N while its state is `starting` or `running`
(the "Working" badge). `requires_action`, `idle`, `stopped`, `failed`
and `finished` do not, so an agent waiting for an approval frees its
slot and the next task starts (owner's decision: otherwise N waiting
agents would end the night).

N counts every working session on the server, the ones the owner
started by hand too, because the limit is there to protect the machine
and the account's usage.

An idle session keeps its claude process until the idle timeout of the
sessions design, so N bounds the agents doing work at once, not the
processes or the memory they hold.

### 3.3 Which task is next

Candidates are tasks that:

- belong to a project chosen in the settings whose `repo_path` is set
  and is a directory (projects without one are skipped even when chosen),
- are in a status whose category is `todo`,
- have no session in `starting`, `running`, `requires_action` or `idle`
  (the states a start is rejected for with 409),
- have not been tried by the scheduler in the current window occurrence
  (3.5),
- do not carry the label of a work kind with `skip_auto_start` that the project
  uses (decision tasks, see `2026-12-13-fuda-decision-tasks-design.md`
  section 5). Manual and bulk starts still take them.

They are taken in the order of the Priority view: P0, P1, P2, P3, then no
priority, and within a priority by rank. Ranks of different projects
compare as strings, which is a stable order even if it has no meaning
across projects. The display ID breaks any tie.

### 3.4 The loop

The scheduler wakes once when the server starts, then once a minute, and
right away when the settings change. On each wake, while a window is
active, auto start is on, agent sessions are available (sessions design
4.14), no rate limit stop applies (3.6), and fewer than N sessions are
working, it starts the next candidate and waits for that start to return
(up to the 30 seconds of sessions design 4.7).

A wake starts at most one session. A start that fails does not count, so
the wake goes on to the next candidate, checking the setting, the
window and the availability again first. One start per wake means
filling N slots takes N minutes, which is fine at night. It also means a
first turn that ends at once (a usage limit reported only as a failed
turn frees its slot right away) is seen on the next wake before more
tasks are started, instead of the whole Todo list being drained in one
go. The manager's `Notify` only wakes subscribers of one session, so a
server-wide wake on state changes is not added.

A start goes through the same manager `Start` as `POST
/api/v1/tasks/{id}/agent-sessions`, with the prompt template filled in
(3.7) and the configured model, effort and permission mode. So the
worktree, the session row, the move to the first `in_progress` status
and the start comment happen exactly as for a manual start.

### 3.5 Tried once per occurrence

A task the scheduler tried in a window occurrence is not tried again in
that occurrence, whatever the outcome. This keeps a task whose start
fails (502, a worktree that cannot be made) from being retried every
minute. In the next occurrence it is a candidate again if it is still
`todo`.

"Tried" is persisted so that a server restart in the middle of a night
does not retry: a session row with `trigger = schedule` created inside
the occurrence counts. A failure before the session row exists (for
example creating the worktree) leaves only the in-memory mark and the
comment of 3.8, so after a restart that task is tried once more. That is
acceptable.

### 3.6 Usage limit

When any session stores a `rate_limit_event` whose
`rate_limit_info.status` is `rejected` after the current occurrence
began, the scheduler starts nothing more until that occurrence ends.
Any session counts, not only auto-started ones, because the limit is the
account's. Such events are already stored (stream `Keep`).

The shape of a real rejected event has not been captured yet (the test
fixture is written by hand), and claude may report the limit only as a
failed turn or an exit before `system/init`. As a backstop, three auto
starts in a row that fail in one occurrence also stop starts until the
occurrence ends. A start fails when the manager's `Start` returns an
error (a 502, a failure before the session exists, or a session that
becomes `failed` without a `system/init`), or when the first turn of the
session it started ends in an error (the first `result` event has
`is_error` set or a subtype other than `success`), or when that session
is `failed` without any `result` event (it died after `system/init`, for
example on a host or MCP configuration problem). The scheduler checks
the session it started last on the next wake, before starting another:
a first turn that ended in an error, or a session without a result that
is `failed`, counts and gets the comment of 3.8. One that succeeded, or
has no result yet in any other state (`starting`, `running`, `stopped`
and so on), resets the count: the scheduler does not keep waiting for a
session that is still going, so a session that fails later is missed
when N is above 1. A start rejected
because the task already has a session (the owner started it by hand
meanwhile) is skipped and does not count. The count is kept in memory,
so a server restart allows three more failures. Both stops show in the
status line with their reason.

### 3.7 Prompt template

Superseded: automatic starts no longer have a prompt of their own. They use
the Launch template, resolved as in `2026-11-10-fuda-launch-template-design.md`.
The rest of this section still describes how `{url}` is built.

The prompt was a template with the placeholders of the web launch
template: `{id}` (display ID), `{title}` and `{url}` (the task's URL).
The server does not know the address the owner reaches fuda at (its
`url` config is the client's address of the server), so the setting
stores `app_url`: the web client sends its own app URL (origin plus base
path, the one the web launch template uses) with every save, and `{url}`
is built from it as the web client builds it.

### 3.8 Records

- The session row gets `trigger`: `manual` (default, every existing row)
  or `schedule`.
- The task activity gets a new field `agent_auto_start` instead of
  `agent_session` for an auto start, new value the session ID. The web
  activity list writes it as "<actor> auto-started an agent session".
  The `agent_session.started` event payload gets `"trigger": "schedule"`.
- The actor of everything the scheduler writes is `fuda-auto-start`.
- The start comment is the usual one with "Auto-started" instead of
  "Started".
- A start that fails leaves a `failed` session as a manual one does
  (badge Failed, which the browser notification announces) when it got
  that far. Every failed auto start also adds a comment
  `Auto start failed: <reason>` to the task, so the owner sees it in the
  morning even when no session was created (the manager's start error
  does not say which case it was).
- The scheduler logs each start, skip reason and the rate limit stop at
  info level.

### 3.9 Settings

Superseded: the target projects are no longer `project_ids` in this setting.
Each project has an `agent_auto_start` flag (the `projects.agent_auto_start`
column, changed with the project's `PATCH /api/v1/projects/{prefix}` and the
checkbox in its Settings, as for `refine_auto_start`). The server answers 422
when it is turned on for a project without a `repo_path`, and the scheduler
only looks at projects with the flag on. Migration 00048 carried the old
`project_ids` over, and an old `project_ids` key in a stored value is ignored (a PATCH
body that still carries it is rejected as an unknown field). Read the JSON below and the bullets without that field.

One server setting, stored as JSON under the `agent_auto_start` key of
the `settings` table and returned and changed through `GET`/`PATCH
/api/v1/settings` as `agent_auto_start`:

```json
{
  "enabled": false,
  "windows": [
    { "days": ["mon", "tue", "wed", "thu", "fri"], "start": "01:00", "end": "06:00" }
  ],
  "max_working": 1,
  "project_ids": ["01M5S7..."],
  "model": "",
  "effort": "",
  "permission_mode": "auto",
  "app_url": "https://fuda.example.ts.net/"
}
```

- `max_working`: 1 to 10, default 1.
- `model`, `effort`, `permission_mode` take the values of the start
  dialog (sessions design 4.9); empty means the Claude Code default.
  `permission_mode` defaults to `auto`, the start dialog's first choice,
  since nobody is there to approve.
- Validation (422): times as `HH:MM`, at least one day per window,
  start different from end, known weekdays, known option values. Unknown project IDs are dropped when
  read, so deleting a project needs no cleanup.
- The PATCH replaces the whole `agent_auto_start` object.
- `GET`/`PATCH /api/v1/settings` are served next to the refine
  manager, which the server always builds, and a refine model change
  runs a claude probe. A PATCH that changes only the auto start object
  runs no probe.

### 3.10 Preferences

The "Server" section of Preferences gets an "Agent auto start" group:

- "Start agents on Todo tasks automatically" toggle.
- Windows: one row per window with weekday toggles (Mon to Sun), start
  and end time inputs and a remove button, plus "Add window".
- "At most N agents working at once" number input.
- Projects: superseded, see 3.9. Preferences only says that the projects are
  chosen in each project's Settings.
- Prompt (textarea, as the launch template is, with the same placeholder
  hint, a preview filled with the launch template's sample task, and a note
  that it is separate from the Launch template in project settings, which
  automatic starts do not use; that template's hint says the same the other
  way round),
  Model, Effort and Mode selects with the start dialog's options.
- A line under the toggle with the scheduler's state: "Active until
  06:00, 1 of 2 working", "Stopped until 06:00: usage limit reached",
  "Next window: Mon 01:00", or "Agent sessions are not available:
  <reason>". It comes from a read-only `status` object next to the
  settings in the `GET` response. The group names the server's time
  zone under the windows (for example "JST (UTC+09:00)", from the
  status's `time_zone` and `utc_offset_minutes`), and the status times
  are shown in it, not in the browser's zone.

Saving works as the other server settings in that section.

## 4. Testing

- Window math with a fixed clock: inclusive start, exclusive end, past
  midnight belonging to the starting weekday, overlapping windows, the
  next window for the status line, the server's local zone.
- Scheduler with a fake starter and clock: the limit N with manual
  sessions counted, `requires_action` freeing a slot, the Priority view
  order, chosen projects only, projects without a repository skipped,
  tried once per occurrence (including after a restart through
  `trigger = schedule` rows), the rate limit stop, the backstop after
  three failed starts and its reset, nothing outside
  windows, nothing while sessions are unavailable or auto start is off.
- Store: the `trigger` column, the `agent_auto_start` activity, the
  setting's validation and round trip.
- Server: settings GET and PATCH with the new object and the status.
- Web: the Preferences group (edit, add and remove windows, validation
  messages from the server, the status line) and the activity text.

## 5. What the owner decided

- Ready means the status category `todo`, which the play-mark dot
  already shows in the task list.
- Fixed times, switchable per weekday, several windows if possible.
- Up to N at once; when one stops working, the next starts. Order of
  the Priority view.
- Prompt, model, effort and permission mode are server settings.
- Agents that wait for the owner: the notification. Web Push is out of
  scope here and the night-time preference is recorded on the Web Push
  task.
- The scheduler lives in the fuda server.
- Only projects chosen in the settings, and never one without a
  `repo_path`.
- A dedicated activity kind marks auto starts.
- When a window ends, starts stop and running agents continue.
- N counts only working sessions; waiting ones free their slot.
- After a usage limit rejection, no more starts in that window; resuming
  after the reset is the separate rate limit task.

## 6. Left to the builder (calls made while writing)

- N counts manual sessions too (3.2).
- Cross-project order by rank string, then display ID (3.3).
- Tried once per occurrence, persisted through `trigger` (3.5).
- Overlapping windows merge into one period (3.1).
- The once-a-minute wake without a server-wide state hook (3.4).
- The backstop of three failed starts in a row (3.6).
- `app_url` sent by the web client for `{url}` (3.7).
- Any session's rejection stops auto starts (3.6).
- Actor `fuda-auto-start`, the activity field name, the comment texts.
- `max_working` range and default, and the default prompt.
- The status line in Preferences (3.10).
- Where the scheduler sits in the server (next to the agent manager's
  sweeper) and how the settings handler reaches it.
