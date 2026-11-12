# fuda schedules

Status: decided 2026-11-13. Adds recurring task creation to the domain model
of `2026-10-24-fuda-design.md` (section 4.4).

## Intent

Some work comes back on a fixed rhythm: a weekly review, a monthly dependency
check. A schedule pairs a template task with a cron expression, and the server
creates a new task from the template each time the expression comes due. The
owner picks the status of the created tasks per schedule, so a schedule can
feed the agent auto start (a todo status) or the morning triage (the project's
default status).

## Decisions

- The template is a real task of the project, referenced by the schedule. It
  keeps every task feature (Refine, labels, comments, images) without a second
  implementation, and it is not a task type with behavior (design section 2,
  anti-goals). A task is a template because a schedule points at it, not
  because of a flag on the task.
- Templates stay out of the way: the task list, search, `open:` counts in
  project, milestone and label summaries, the agent auto start, the refine
  auto start (and its sign-in retry) and the inbox auto sort skip them. They
  open from the Schedules page and keep working in the task detail, so a
  manual Refine can rewrite them.
- A schedule cannot be created in the inbox project, and a template cannot be
  moved to another project (409). Deleting the schedule deletes its template.
  Deleting the template deletes its schedule.
- Cron expressions have five fields (minute, hour, day of month, month, day
  of week), evaluated in the server's local time zone like the auto start
  window. Each field takes `*`, numbers, ranges `a-b`, lists `a,b` and steps
  `*/n` or `a-b/n`. Day of week is 0 to 7 (0 and 7 are Sunday). When both day
  of month and day of week are restricted, a day matches either, as in
  standard cron. Names (`MON`, `JAN`) and macros (`@daily`) are not
  supported. An invalid expression is 422.
- A disabled schedule creates nothing. Slots that pass while it is disabled
  are dropped, not made up when it is enabled again.
- A created task copies the template's title, body, type, priority, labels and
  milestone. It is appended at the end of the project's list. Parent,
  relations, comments and images are not copied.
- `{date}` in the template's title and body becomes the date of the slot that
  created the task (`YYYY-MM-DD`, local time). Other text is kept as is.
- The status of created tasks is chosen per schedule from the project's
  statuses. Unset (the default) means the project's default status at the
  time the task is created, which is Backlog in the initial set. Only a todo
  status makes the task an auto start candidate, and then only when the
  project is opted in and the time is inside the window.
- `skip_if_open` (default off): when the task created by the schedule's
  previous run is still open (category neither done nor canceled), a slot
  creates nothing. Off, every slot creates a task, like cron.
- Each schedule keeps `handled_until`, the latest slot it has dealt with.
  Creating the schedule, changing its expression and enabling it set it to
  the current time, so earlier slots never fire. A tick creates at most one
  task per schedule: when several slots passed while the server was down, the
  latest one fires once. Creating the task and advancing `handled_until`
  happen in one transaction, so a restart neither repeats nor loses a run.
  A skipped slot advances `handled_until` too.
- Writes from the scheduler carry the actor `fuda-schedule`. They fire
  `task.created` like any other create.
- The first release covers the REST API and the web UI. MCP tools and CLI
  commands are not part of it, as with labels.

## Data

```
schedules(id, project_id -> projects ON DELETE CASCADE,
          template_task_id -> tasks ON DELETE CASCADE, UNIQUE,
          cron, status_id -> statuses (NULL = project default),
          enabled, skip_if_open, handled_until, created_at, updated_at)
schedule_runs(task_id -> tasks ON DELETE CASCADE, PRIMARY KEY,
              schedule_id -> schedules ON DELETE CASCADE,
              slot_at, created_at)
```

`schedule_runs` records which schedule created a task and for which slot. The
latest row of a schedule is its last created task.

## API

- `GET /api/v1/projects/{prefix}/schedules`: schedules ordered by template
  title, each with `template` (`{id, display_id, title}`), `cron`, `status`
  (name or null), `enabled`, `skip_if_open`, `next_runs` (the next three
  slots, empty when disabled) and `last_task` (`{id, display_id, title,
  status_category, slot_at}` or null).
- `POST /api/v1/projects/{prefix}/schedules`: `{title, body?, cron, status?,
  enabled?, skip_if_open?}` creates the template task (project default type
  and status) and the schedule in one transaction. `enabled` defaults to true.
- `PATCH /api/v1/schedules/{id}`: `{cron?, status?, clear_status?, enabled?,
  skip_if_open?}`. The template is edited through the task API.
- `DELETE /api/v1/schedules/{id}`: deletes the schedule and its template. 204.
- `GET /api/v1/cron/preview?expr=...`: `{next: [5 times]}` from now, or 422.
  The form uses it to show the coming slots while the owner types.
- Task detail gains `schedule_template` (`{schedule_id}` when the task is a
  template) and `schedule_run` (`{schedule_id, template_display_id,
  template_title, slot_at}` when a schedule created it). Each is left out
  of the JSON when it does not apply.
- Events: `schedule.created`, `schedule.updated`, `schedule.deleted` (id and
  template display ID).
- Export carries `schedules` and `schedule_runs` per project. Import accepts
  snapshots without them, so the snapshot version does not change.

## Web UI

- A Schedules page at `/p/$prefix/schedules`, with a Rail entry after Labels.
- Each row shows the template title (a link to the template's detail), the
  expression, the next run, the status, an enabled switch, the skip option,
  and the last created task as a link. Rows edit the expression, status and
  skip option in place and can be deleted after a confirmation.
- The New schedule form takes a title, an expression with a live preview of
  the coming slots (or the parser's error), a status (Project default plus
  the project's statuses) and the skip option. A todo status shows a hint
  that the agent auto start picks the task only when the project is opted in
  and the time is inside the window. The title field mentions `{date}`.
- The detail of a template shows a notice that it is the template of a
  schedule, with a link to the Schedules page. The detail of a created task
  names the schedule's template as a link.

## Out of scope

- One-off scheduled creation (a single date and time).
- Starting agents on created tasks beyond what the auto start already does.
- Copying images, the parent or relations of the template.
