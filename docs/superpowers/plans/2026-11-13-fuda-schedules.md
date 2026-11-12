# Schedules Implementation Plan

Spec: `docs/superpowers/specs/2026-11-13-fuda-schedules-design.md`. Tests
first, one commit per task.

## Task 1: Cron expressions

- [ ] `internal/cron`: `Parse(expr) (*Schedule, error)` for five fields
  (`*`, numbers, `a-b`, `a,b`, `*/n`, `a-b/n`, day of week 0 to 7) and
  `(*Schedule).Next(after time.Time) time.Time` returning the first slot
  strictly after `after` in `after`'s location, minute precision. Day of
  month and day of week OR together when both are restricted.
  `(*Schedule).Latest(after, now)` returns the last slot in `(after, now]`
  and whether there is one.
- Tests: `internal/cron/cron_test.go` (valid and invalid expressions, month
  ends, leap day, DOM/DOW OR, step ranges, DST gap in a fixed zone, Latest
  across many missed slots).

## Task 2: Store

- [ ] Migration `00051_schedules.sql` with `schedules` and `schedule_runs`.
- [ ] `internal/store/schedule.go`: list (with last run), create (template
  task plus schedule in one transaction, 422 in the inbox project or on a bad
  expression), update (expression or enable resets `handled_until`), delete
  (with the template), `ListEnabledSchedules`, and `FireSchedule(ctx, id,
  slot, handledUntil)` that, in one transaction, checks `handled_until` is
  unchanged and the schedule enabled, honors `skip_if_open`, creates the task
  from the template (`{date}` replaced), records `schedule_runs`, and moves
  `handled_until` to the slot.
- [ ] `CreateTask` body moves to `createTaskTx` so the fire path reuses it.
- [ ] Templates left out of `buildWhere` (list and search), project, milestone
  and label counts, `AutoStartCandidates`, `RefineAutoStartCandidates`,
  `TakeSignInRetries`, `SortAutoStartCandidates`. `MoveTaskToProject` refuses
  a template (409).
- [ ] Task detail carries `schedule_template` and `schedule_run`.
- [ ] Export and import carry `schedules` and `schedule_runs`.
- Tests: `internal/store/schedule_test.go`, export round trip in
  `data_test.go`.

## Task 3: Scheduler and API

- [ ] `internal/schedule.Scheduler` (`Tick`, `Run`), started from
  `internal/cli/server.go` every minute with `time.Now`. It lists enabled
  schedules, computes `Latest(handled_until, now)` and fires the due ones.
- [ ] `internal/server/api_schedule.go`: list, create, update, delete, cron
  preview. OpenAPI and `web/src/api/schema.d.ts` regenerated.
- Tests: `internal/schedule/scheduler_test.go` (fake clock, restart does not
  repeat, missed slots fire once, skip_if_open, todo status becomes an auto
  start candidate and backlog does not), `internal/server/api_schedule_test.go`.

## Task 4: Web

- [ ] Queries and mutations for schedules and the cron preview, MSW handlers.
- [ ] Route `/p/$prefix/schedules`, Rail entry after Labels.
- [ ] `SchedulesScreen`: list, New schedule form with live preview and the
  todo hint, inline edit, enabled switch, delete with confirm.
- [ ] Task detail notices for templates and created tasks.
- Tests: `SchedulesScreen.test.tsx`, Rail test, task detail notice test.

## Task 5: Verify

- [ ] `make ci` and `make web-e2e` pass.
