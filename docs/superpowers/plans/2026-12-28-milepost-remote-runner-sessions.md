# Agent sessions on a remote runner: implementation plan

Spec: `docs/superpowers/specs/2026-12-27-milepost-remote-runner-design.md`,
sections 5.3, 5.4, 6, 7, 8.2, 10 and 12. This is slice 5 of its section 13.

A short series of pull requests. Test first in each task. A project with an
empty runner list keeps the direct path: its existing tests must pass unchanged,
and no `runner_jobs` or `runner_work` row is written for it. Until the last
pull request of the series, starting a session on a Remote Runner is refused
with the reason, so `main` never has a session that can start but not finish.

Out of scope: the web UI for runners, the waiting and offline display, and the
preview link (slice 6).

## Shape

The manager in `internal/agent` keeps its steps. What changes is where a step
runs: each step asks for the place of its project or session, and a place is the
set of interfaces slice 2 made (`WorktreeRunner`, `LocalGit`, `GitHub`,
`RepoReader`, `MergeCheck`, the spawner). `local` has the implementations of
today. A Remote Runner has ones that put a job in the queue and wait for it.

A job has a key made of the owning work and its step. After a server restart the
same work runs again from its first step: a step that was done answers from its
stored result, and the first one that was not done goes on. That is why no step
number has to be stored.

## Pull request 1: session token and host protocol

- [x] **Task 1: tokens in the store.** Migration `00074_runner_sessions.sql`
  (`runner_session_tokens`), issue, look up, end. Ended with the session, by a
  new launch and by revoking the runner.
- [x] **Task 2: the allowlist.** `internal/server/api_session.go`: method and
  route to scope. A test walks every registered route and compares it with a
  table, so a new endpoint fails the test until someone decides about it.
- [x] **Task 3: host endpoints.** 410 for an ended token, the host token is
  mandatory with a session token, the host tells its highest spooled number.
- [x] **Task 4: the host.** 410 ends the upload loop too, five 401 in a row end
  a host on a runner.
- [x] **Task 5: the CLI on a runner.** `MILEPOST_TOKEN_FILE`, the project facts
  next to the token, and the guard that falls back to them.

## Pull request 2: operations and places

- [x] **Task 6: kinds.** `worktree.*`, `session.*`, `git.*`, `gh.*`,
  `check.merge`, `disk.report`, `repo.create`, runner protocol 3.
- [x] **Task 7: the runner side** in `internal/runner/ops`.
- [x] **Task 8: the queued side** of each interface, with a late result of a
  one-shot job and the pinned read that confirms the state after a loss.

## Pull request 3: a session from start to finish

- [x] **Task 9: start, Ask, resume, stop** at the place of the session, with the
  waiting start, its cancel, and going on after a server restart.
- [x] **Task 10: finish, merge, cleanup**, with `runner_cleanups`.
- [x] **Task 11: process safety.** No signal and no PID for a session that is not
  on `local`.

## Pull request 4: a runner that is away

- [x] **Task 12: session state** from the heartbeat, per the table in 7.3.
- [x] **Task 13: messages** kept in `agent_messages` until the host is back.
- [ ] **Task 14: background work**: pull request watch, auto start, auto resume.
- [ ] **Task 15: disk** per runner, settings in the heartbeat reply, revoking.
- [ ] **Task 16: end to end** with a server that has no tools and a stub runner,
  the switch that allows remote starts, and the documents.
