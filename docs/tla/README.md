# TLA+ models

milepost keeps small TLA+ models for the parts where several loops or processes
interleave outside any single transaction. TLC visits every reachable state, so
it covers interleavings a unit test does not think of. There are two models, and
more are added only where it pays off.

## Running

```
make tla
```

Needs Java 11 or newer. `scripts/tla.sh` downloads `tla2tools.jar` 1.7.4 (MIT)
from the TLA+ GitHub release into `bin/` on first use, checks it against the
SHA-256 pinned in the script, then runs TLC with one worker (a stable
counterexample order) on every `docs/tla/*.cfg`. Inside a network sandbox, allow
`github.com` and `release-assets.githubusercontent.com` for the first run.

`make tla` is not part of `make ci` and there is no CI job for it. TLC needs a
JVM that no other job installs, and a model only needs a re-run when the code it
follows changes. When you change one of the files listed under "Follows", re-run
it and update the model in the same commit.

The tool choice follows the other repository of the owner that already uses it
(a pinned `tla2tools.jar` run by TLC, plain TLA+ with no PlusCal, one `.cfg` per
model).

## Models

### `AutoSlots.tla`: auto start and auto resume sharing `max_working`

Follows `internal/autostart/scheduler.go` (`Tick`), `internal/autoresume/resumer.go`
(`Tick`, `resume`), `internal/agent/manager.go` (`SendAutoResume`), `internal/store/agent_resume.go` (`DueAgentResumes`,
`TakeAgentResume`) and `WorkingAgentSessions` in `internal/store/agent.go`.
Design: `docs/superpowers/specs/2026-11-01-fuda-agent-auto-resume-design.md`
section 4.3 and the auto start design.

Three sessions, `max_working` 2, at most 2 resumes in a row (the code uses 3;
the count logic is the same for any bound). Each tick is several steps, so the
loops interleave with turn ends, the clock and the owner. The model keeps the
read of the counts apart from the start, and the claim (`TakeAgentResume`) apart
from the send.

| Config | What the owner does | Checked |
| --- | --- | --- |
| `AutoSlots.cfg` | nothing | `WorkingBounded` (working never exceeds `max_working`), `PendingMeansIdle`, `LockMatchesTick`, `FinishedStaysFinished`, and `DueIsHandled` (a due resume is eventually taken, dropped or cancelled) |
| `AutoSlotsManual.cfg` | may message or finish an idle session at any time | `PendingMeansIdle`, `LockMatchesTick`, `FinishedStaysFinished` |

Result on 2026-11-28: both pass. `AutoSlots.cfg` visits 23,393 distinct states,
`AutoSlotsManual.cfg` 215,496, a few seconds each.

Deliberate mutation: with `UseLock = FALSE` (no shared slot mutex, copy the
config and change the constant) TLC reports `WorkingBounded` violated in 12
steps: auto start reads a free slot, the resumer claims it and sends, then auto
start starts a session. This is what the mutex in `scheduler.go` and
`resumer.go` prevents, and it shows the model can fail.

Assumptions the model makes, to check when the code changes:

- `Manager.Send` has put the session in `working` by the time the resumer tick
  releases the mutex (the ack waits for the host, which records the message).
  If the state changed later, auto start could see a free slot that is taken.
- The resumer's message event clears a `resume_at` set meanwhile (design 4.2).
  Without that, a session could be working with a pending resume.
- `DueAgentResumes(now + margin)` is the reservation auto start counts. The
  model treats "soon" and "due" the same there.
- Fairness: the resumer is not starved off the mutex forever (`SF` on
  `ResumeBegin`, which Go's `sync.Mutex` starvation mode backs). A starved
  resumer would break `DueIsHandled`.

Left out: priority order (the model picks any due session), server shutdown and
`RestoreAgentResume`, the 24 hour sign-in retry kind, sessions that are not the
task's newest, manual starts through the API (the owner is not bound by the
limit), and the real clock.

#### Findings

`AutoSlotsManual.cfg` leaves out `WorkingBounded`, which does not hold when the
owner acts at any time. It is not a bug of the loops: the owner's message or
manual start works past `max_working` on purpose.

`FinishedStaysFinished` once failed here too. If the owner finished a session
between `TakeAgentResume` and `Manager.Send`, `Send` reopened it (the
`AgentFinished` branch of `resume` in `internal/agent/manager.go`), and TLC
found it in 9 steps. Fixed: the resumer now calls `Manager.SendAutoResume`,
which returns `ErrFinishedNotResumed` for a session that is finished once the
resume claim is held, and the resumer drops the claim without a comment. The
owner's own `Send` still continues a finished session. The model follows this in
`ResumeSend`, and `AutoSlotsManual.cfg` checks the property again.

### `RunnerJobs.tla`: one job of the runner queue

Follows `internal/store/runner_job.go` (`ClaimRunnerJobs`, `HeartbeatRunner`,
`SweepRunnerJobs`, `ReportRunnerJob`, `CancelRunnerJob`, `GraceRunners`) and
`internal/runner/worker/worker.go`. Design:
`docs/superpowers/specs/2026-12-27-milepost-remote-runner-design.md` sections 5.1
and 5.3 to 5.5.

One job and two runners. The server and the runners stop and start at any
moment, answers get lost, a report arrives more than once, and leases run out on
both sides. The repeatable configs give up after 2 losses (the code uses 3, the
count logic is the same), and a runner hands the job back at most once.

| Config | What differs | Checked |
| --- | --- | --- |
| `RunnerJobs.cfg` | a job that only reads | `AtMostOneResult`, `AloneWhileLeased` (two runners never both work under a lease they believe in), `LostMeansFailed`, `EndsOnce` (an end is final, but for one late result) |
| `RunnerJobsOneShot.cfg` | a job that changes something | the same, `OneShotBeginsOnce`, and the two properties of `RunnerJobsLive.cfg` |
| `RunnerJobsTakeover.cfg` | a second process with the same token takes a runner over | the same as `RunnerJobs.cfg` without `AloneWhileLeased`, which does not hold until the first process hears of it |
| `RunnerJobsLive.cfg` | one runner, with takeover | `WaitingIsClaimed` (a waiting job is claimed while a runner stays online) and `JobEnds` |

Result on 2026-12-28: all pass. `RunnerJobs.cfg` visits 381,440 distinct states,
`RunnerJobsOneShot.cfg` 2,208, `RunnerJobsTakeover.cfg` 460,880 and
`RunnerJobsLive.cfg` 33,532, at most 11 seconds each. `RunnerJobsLive.cfg` is
separate because checking its properties on the larger spaces did not end within
a minute.

Deliberate mutations, to show that the model can fail:

- `UseToken = FALSE` in `RunnerJobs.cfg` (a report counts whatever its claim
  token): `AloneWhileLeased` is violated in 10 states. A stale "handed back"
  frees the job while another runner works on it.
- `ClearLost = FALSE` in `RunnerJobsOneShot.cfg` (a late result does not end the
  wait for one): `AtMostOneResult` is violated in 9 states.

Assumptions the model makes, to check when the code changes:

- The runner counts its lease from before it sent the request, so its view never
  ends later than the server's.
- The runner notices the end of a lease at once. The code looks every second or
  so, which is the short overlap section 5.3 of the design accepts.
- A new process delivers the results on disk before its first heartbeat.

Left out: several jobs, slots, the order of runners and who may claim (table
tests in `internal/store/runner_job_test.go`), adding and deleting jobs,
revocation, logs and the real clock.

## Other candidates

Judged while writing the pilot, from the code and the specs. None is modelled.

| Candidate | Verdict |
| --- | --- |
| Agent session state transitions (`internal/model/agent.go`, 7 states) | Worth a model later. Many exception rules, but the inputs are events from the `claude` process, so most of the effort goes into deciding what to model. A table-driven Go test of the transition function covers a single-process state machine at lower cost. Do it when a transition bug shows up. |
| Offline write queue (`web/src/offline/replay.ts`) | Low value. One tab flushes at a time (Web Locks), so concurrency is narrow, and the ordering and `maybeSent` rules are plain code a unit test covers. |
| Updater protocol (`internal/updater/state.go`) | Low value. Two processes and two files, already protected by `O_EXCL` and atomic rename. Few bugs left to find. |
| Refine state (`internal/model/refine.go`) | Not worth it: three states. |
