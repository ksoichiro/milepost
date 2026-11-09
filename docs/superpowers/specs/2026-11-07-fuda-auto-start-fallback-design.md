# fuda auto start fallback: switching Backend when the usage limit is hit

Status: decisions made by the owner on the task on 2026-11-07. Builds on the
auto start design (`2026-11-01-fuda-agent-auto-start-design.md`) and the Codex
backend design (`2026-11-04-fuda-codex-backend-design.md`), which win where
this document is silent.

## 1. Intent

Auto start used to run on one Backend. When that Backend hit its usage limit,
the period stopped even if the other Backend had quota left. The owner can now
list more than one Backend in priority order, and the scheduler moves on to
the next one while the first is limited.

## 2. Behavior

### 2.1 Settings

`agent_auto_start` keeps its flat `backend`, `model`, `effort` and
`permission_mode` as the first (highest priority) Backend. A new `fallbacks`
list holds the following ones in order, each with its own `backend`, `model`,
`effort` and `permission_mode` (the choices differ per Backend, so they are
never shared). A fallback's `backend` must be `claude` or `codex`, and no
Backend may appear twice (an empty primary `backend` counts as `claude`).
Default `[]`, so existing values keep working.

### 2.2 Choosing the Backend

On every tick the scheduler walks the list from the top and uses the first
Backend that is not limited. A Backend is limited until time T when:

- a `rate_limit_event` with status `rejected` is stored for it since the
  period began and its `resetsAt` is still in the future (T). A rejection
  without a usable `resetsAt` limits the Backend until the period ends, as
  before.
- its latest reported plan usage has a window at 100% or more whose reset is
  still in the future (T is that reset).
- an auto start on it was abandoned (2.3) in this period, until the reset time
  of its rejection or, when none is known, until the period ends.
- its sign-in failed (2.6), until the period ends.

Because this is evaluated per tick, a Backend whose limit reset inside the
period is used again, and the scheduler goes back to the higher priority
Backend then. When every Backend is limited, nothing is started until the
earliest T (the status line says so). The 3-in-a-row failure backstop is
unchanged and still stops the whole period.

Only new sessions pick a Backend. A started session, including an auto
resumed one, keeps the Backend it was created with.

### 2.3 Abandoning a start that hit the limit

When the first turn of an auto started session ends in an error that is a
usage limit (a rejected event for its Backend, or a result text that says so)
and another Backend is configured, the scheduler abandons the session instead
of counting a failure:

1. It stops the host and force-removes the worktree and branch.
2. It deletes the session row (events cascade), the branch record and the
   start comment, and puts the task back in the status it had before the
   start.
3. It marks the Backend limited (2.2) and removes the task from `tried`, so
   the next tick starts it on the next Backend.

Each task is abandoned at most once per configured Backend in a period, and
every abandon limits one more Backend, so this cannot loop. If removing
anything fails, the session stays and counts as a failed start as before.
With a single Backend configured, nothing is abandoned: the old behavior
(comment `Auto start failed: ...`, count towards the backstop) is kept.

A comment on the task records the switch ("Auto start used Codex because
Claude Code hit its usage limit.").

### 2.6 A Backend that is not signed in

A first turn or a `Start` that fails with a sign-in error (`signin.Failure`:
an expired or missing claude login, a Codex 401) is not a failed start and
does not count towards the backstop. It is judged before the usage limit
text, because the expired-login message says "reached its time limit". The
Backend is limited until the period ends: nothing in the stored data tells
when the owner signs in again, and the session left behind is continued by
the sign-in resume of the auto resume design (4.10), which is counted in the
slots (`working + len(pending)`).

- With another Backend left (the same bound as 2.3), the session is abandoned
  as in 2.3, or the failed `Start` is retried, and the task starts on the next
  Backend. The comment reads "Auto start used Codex because Claude Code is not
  signed in.", the status `reason` "Claude Code is not signed in, using
  Codex", and the Web Push body "Claude Code is not signed in".
- Otherwise the session is kept for the sign-in resume, and no new session is
  started on that Backend. A `Start` that failed before `system/init` leaves
  no session and gets a comment saying the Backend is skipped. When every
  Backend is limited this way the status is `stopped` with "not signed in".

### 2.4 Notification

When a session is started on a Backend other than the first one, a Web Push
notification says so ("<ID> started on Codex", body: the Claude Code usage
limit). It follows the quiet hours like the other notifications.

### 2.5 Status line

`GET /api/v1/settings` status gets `backend`: the Backend the next start would
use, empty when none. The state is `active` while any Backend can start. When
the first Backend is limited and a later one is used, `reason` says
"Claude Code usage limit reached, using Codex". When all are limited the state
is `stopped` with "usage limit reached" and `until` is the earliest reset.

## 3. Preferences

The "Agent auto start" group shows the first Backend's selects as before and,
below them, "Fallback" rows (Backend, Model, Effort, Mode, remove) with an
"Add fallback Backend" button. A Backend already in use is not offered.

## 4. Not in this design

- Automatic Refine (`refine_auto_backend`) switching Backend. This is designed
  separately in `2026-11-07-fuda-refine-auto-fallback-design.md`.
- The manual Start agent dialog suggesting another Backend.
