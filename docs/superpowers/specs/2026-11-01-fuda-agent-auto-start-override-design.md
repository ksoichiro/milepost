# fuda agent auto start override: forcing auto start on or off for a while

Status: decisions made by the owner on the task on 2026-11-01. Builds on
the agent auto start design (`2026-11-01-fuda-agent-auto-start-design.md`),
which wins where this document is silent.

## 1. Intent

Windows describe the usual week. Holidays and days when the owner works at
other hours need an exception. The owner can force auto start on or off
whatever the windows say, for a set number of hours. The override always
ends: after its time, or when the owner clears it, the windows apply again.
This keeps a forgotten override from lasting.

## 2. Behavior

- An override has a mode (`on` or `off`), a start (`since`) and an end
  (`until`). There is at most one. Setting a new one replaces it.
- `on`: the scheduler is active from `since` to `until`, outside every
  window and also when `enabled` is off. The span is one period in the sense
  of design 3.1: "tried" (3.5) and the stops of 3.6 (usage limit, three
  failed starts) last until `until`, and sessions started inside it count as
  tried by their `schedule` trigger. Sessions still need `unavailable()` to be
  empty.
- `off`: the scheduler starts nothing until `until`, also inside a window.
  Sessions already running keep running.
- At `until` the override is deleted and the windows and `enabled` apply
  as if there never was one. Clearing early does the same.
- The override span is its own period. When an `on` override begins or ends
  inside a window, the period changes, so "tried" and the stops of 3.6 start
  over for the new period.
- The scheduler deletes an expired override only if the stored one still ends
  at the time it saw expire, so an override the owner sets at that moment is
  kept.
- Sessions started during an `on` override keep `trigger = schedule` and the
  scheduler's actor; nothing else tells them apart.

## 3. API

- `PUT /api/v1/agent-auto-start/override` with `{"mode": "on"|"off", "hours": 1..24}`
  sets the override from now (422 for another mode or an hours value outside
  1 to 24). `hours` is a whole number.
- `DELETE /api/v1/agent-auto-start/override` clears it (204, also when there
  is none).
- Both wake the scheduler and write one line to the server log with the
  actor. Nothing is written to a task. There is no CLI or MCP command.
- `PUT` answers with the override (`mode`, `since`, `until`).
- `GET /api/v1/settings` returns `agent_auto_start_status.override`
  (`mode`, `since`, `until`) or `null`. An override whose time has passed is
  reported as `null` even before the scheduler deletes it.

## 4. Storage

One row of `settings`, key `agent_auto_start_override`, value
`{"mode":"on","since":"<RFC 3339>","until":"<RFC 3339>"}`. It is separate
from `agent_auto_start` so that saving the Preferences form never touches
it. It survives restarts. An expired row is deleted by the scheduler on its
next tick.

## 5. Web

- Preferences, "Agent auto start": the status line reads "Manually on until
  15:00" or "Manually off until 15:00" (server time zone) while an override
  lasts, in place of the usual line. A manual on adds the usual detail after
  it (", 1 of 2 working", ", stopped: <reason>"). Under it: an hours input (default 8,
  1 to 24), "Turn on for N hours", "Turn off for N hours", and "Clear manual
  setting" while an override lasts. These act at once, not on Save.
- Command palette: "Agent auto start: turn on manually" and "turn off
  manually" open a small dialog with the hours input. "Agent auto start: clear
  manual setting" is offered only while an override lasts and acts at once.
- Both inputs start with the last hours used successfully in this browser, or
  8 if none is stored. Editing or a failed request does not save the value.

## 6. Testing

Store: validation, set, replace, get, clear, expiry. Scheduler: on outside a
window and with `enabled` off, off inside a window, expiry returns to the
windows, tried once per override period, usage-limit stop under `on`, clear
mid-run, status. API: set, validation errors, clear, status field. Web:
status text, buttons and their requests, palette commands.
