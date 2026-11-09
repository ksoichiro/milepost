# fuda automatic refine fallback: switching Backend at the usage limit

Status: decisions made by the owner on the task on 2026-11-07. Follows the
auto start fallback design (`2026-11-07-fuda-auto-start-fallback-design.md`,
which left this out in its section 4). It changes one rule of the refine
design (4.6, no automatic retry) and one non-goal of the auto resume design
(`2026-11-01-fuda-agent-auto-resume-design.md`), for automatic refine only.
The sign-in failure is a second exception to the same rule, described in
`2026-11-10-fuda-refine-auto-sign-in-retry-design.md`.

## 1. Intent

Automatic refine ran on one Backend, the project's `refine_auto_backend`
(else the server default). When that Backend hit its usage limit the run failed
and, because a failed run is still a refinement row, the task left the
candidates and waited for the owner to press Retry. The owner can now name a
fallback Backend and automatic refine moves on to it.

## 2. Behavior

### 2.1 Settings

A server-wide `refine_auto_fallbacks` list in Preferences (`GET`/`PATCH
/api/v1/settings`), in priority order, each `claude` or `codex`, no repeats.
Default `[]`, which keeps the old behavior. The chain of a project is its
`refine_auto_backend` (else the server default) followed by the list without
the Backends already in it. `refine_auto_backend` itself stays a single value.
Unlike auto start, a fallback has no model of its own: each Backend uses the
refine model already stored for it.

### 2.2 Choosing the Backend before a run

An automatic run uses the first Backend of the chain that is installed and not
at its usage limit. A Backend is at its limit when any of these holds:

- an automatic run on it reported `usage_limit` less than 30 minutes ago. The
  CLI gives the reset time only as free text, so a fixed cooldown stands in and
  the Backend is tried again after it. Memory only, lost on restart.
- an agent session on it stored a rejected `rate_limit_event` in the last 7
  days whose `resetsAt` is still ahead.
- the latest plan usage reported by an agent session on it has a window at 100%
  or more whose reset is still ahead.

A rejection without a usable `resetsAt` does not count, because it does not say
how long it lasts. When every installed Backend of the chain is at its limit
the run goes to the first installed one anyway and fails as before (2.4).

### 2.3 Rerunning after a usage limit

When an automatic run fails with `usage_limit`, the Backend is marked limited
(2.2) and, if a later Backend of the chain is installed and free, the same
refinement row moves to it (its `backend` is updated) and runs again. No
failure comment is written for the first attempt. Each Backend is tried at most
once per run, so this cannot loop. Manual refine (the Refine button, Retry)
never switches.

### 2.4 When nothing is left

If the last Backend also reports the limit, the run fails with the usual
`usage_limit` failure comment and Retry, as before.

### 2.5 Notification

A comment on the task, written by the automatic refine actor, says "Auto refine
used Codex because Claude Code hit its usage limit." (or the reverse). It is
written both when a run moves after failing and when the pick skips a Backend
known to be limited. There is no Web Push notification.

## 3. Preferences

The Server section shows "Refine auto fallback Backend" (None, Claude Code or
Codex) under the auto start limit. It stores a list of at most one item, which
is all two Backends can use. The API accepts the full list.

## 4. Not in this design

- Manual refine (Refine, Retry) switching Backend.
- Reading the reset time out of the CLI's message.
