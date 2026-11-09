# fuda automatic refine: trying again after a missing sign-in

Status: decisions made by the owner on the task on 2026-11-09. Sibling of the
agent session version (`2026-11-01-fuda-agent-auto-resume-design.md`, 4.10) and
of the auto start version. It adds a second exception to the refine rule 4.6
(no automatic retry), after the usage limit fallback
(`2026-11-07-fuda-refine-auto-fallback-design.md`), for automatic refine only.

## 1. Intent

An automatic run that failed with the `auth` error kind (Claude Code not
logged in or its login expired, a Codex 401) stayed `failed`. Because a failed
run is still a refinement row, the task also left the candidates of automatic
refine (`RefineAutoStartCandidates` needs a task with no refinement), so it
waited for the owner to press Retry. Signing in again on the server machine
always fixes this, and a refused call returns at once and spends no tokens, so
the run is tried again by itself.

## 2. Behavior

### 2.1 Which runs

Only automatic runs (the `fuda-auto-refine` actor). Manual Refine and Retry
never retry. Nothing is configurable: the retry happens in every project with
`refine_auto_start` on, which is the owner's opt-in already.

### 2.2 Switching first

When an automatic run fails with `auth` and a later Backend of the chain
(`refine_auto_fallbacks`, auto-fallback design 2.1) is installed and not at its
usage limit, the same refinement row moves to it, like the usage limit case. A
comment says "Auto refine used Codex because Claude Code is not signed in." (or
the reverse), and no failure comment is written. Unlike the usage limit, the
Backend is not remembered as unavailable, so the next automatic run tries it
first again: a refused sign-in costs one quick call.

### 2.3 Waiting

When nothing is left to switch to, the run fails as before, with the failure
comment and its Retry button, and is also scheduled: `sign_in_retry_at` is the
failure time plus `store.SignInRetryInterval` (15 minutes) and `sign_in_since`
is the failure time. Both columns are on the failed row, so a restart keeps
them. The Backend of the retry is the one the failed row has, which is the last
one tried when a switch happened first.

### 2.4 Retrying

Every tick of the automatic refine loop (30 seconds) takes the failed runs
whose `sign_in_retry_at` has passed, for backlog tasks of unarchived projects
with `refine_auto_start` on, at most as many as the automatic start limit.
Each gets a new refinement row by the automatic actor on its Backend, with
`sign_in_origin` pointing at the failed row. The schedule of the failed row is
cleared when the retry starts. The retry shares `max_concurrent` with every
other run. The retry has no fallback to switch to, because nothing changed in
the chain since the failure.

- If it succeeds, it is an ordinary run: the proposal comment is written, and
  automatic apply works as usual.
- If it fails with `auth` again, the retry row is deleted and the failed row is
  scheduled for another 15 minutes later. No comment is written, so a day of
  waiting leaves one failure comment, not 96. An event tells open pages to
  refresh the card.
- If it fails otherwise, it is an ordinary failure with its comment.

### 2.5 Giving up

When `sign_in_since` is `store.SignInGiveUp` (24 hours) old, the schedule is
dropped and the comment "Auto refine stopped: the sign-in was not restored
within 24 hours." is written by the automatic actor. This is checked when a
retry becomes due and when a retry fails again.

### 2.6 Cancelling

Any other start of a refinement on the task (Retry, Refine, a later automatic
run) clears the schedule of the task, in the same transaction as the insert.
A retry that has started is a running row, so the unique "one running run per
task" index also keeps two runs apart.

A server restart while a retry is running leaves that row `failed`
(interrupted) and the schedule cleared, so the retries stop and the owner sees
the new failure.

## 3. Web

The failed card shows "Auto refine will try again after HH:MM if the sign-in is
restored." while `sign_in_retry_at` is set. The Retry button stays.

## 4. Not in this design

- Retrying manual runs.
- A Preferences switch: the agent version has `agent_auto_resume`, but automatic
  refine is already opt-in per project.
- Retrying through the whole chain again: a retry uses the Backend of the failed
  row only.
