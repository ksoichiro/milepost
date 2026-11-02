# fuda PR reactions: act on CI results and conflicts of agent pull requests

Status: decisions made by the owner on the task and in the design
conversation on 2026-11-01. Builds on the pull request status design
(`2026-10-31-fuda-pr-status-design.md`), whose non-goal "reacting to status
changes" this document takes up, and on the agent sessions design
(`2026-10-31-fuda-agent-sessions-design.md`) and the agent notifications
design (`2026-10-31-fuda-agent-notifications-design.md`). Those win where
this document is silent.

## 1. Intent

fuda already watches recorded pull requests and shows their CI state and
mergeability, but nothing happens when they change. The owner then finds a
red or conflicting pull request at "Merge and finish" time and has to send
the agent back by hand. Conflicts come up often because several sessions
work at the same time and touch the same files: a pull request can conflict
the moment it is opened, or become conflicting when a sibling is merged
first.

This document makes fuda react on its own: a failed CI run is retried
once, then handed to the agent to fix; a conflict is handed to the agent to
resolve by merging main; a passing run is reported to the agent. When the
agent cannot get there in a bounded number of attempts, fuda stops and
asks the owner through the existing badge and notification.

## 2. Goals, non-goals, anti-goals

### Goals

- CI of a watched agent pull request finishing (passing or failing) and a
  conflict being detected trigger the reactions of section 4 without the
  owner.
- A pull request that becomes conflicting because another pull request of
  the same project was merged is noticed, not only one that conflicts when
  it is recorded.
- When automatic reactions give up, the session shows Needs you and the
  existing browser notification fires.
- No gh, stub mode (`FUDA_AGENT_STUB=1`) or a gh error leaves everything
  as it is today: no reaction, nothing breaks.

### Non-goals

- Pull requests that no agent session of the task owns (owner-recorded,
  Paseo agents, other tools). Ownership is `belongsTo` in
  `internal/agent/manager.go`: the pull request's `agent_id` is the
  session ID, or its branch is the session's branch.
- Changing the task's status on CI results.
- Rebasing and force pushing. Conflicts are resolved by merging the base
  branch. A configurable strategy may come later.
- A longer or continuous watch to wait for CI (the owner kept the current
  watch window). Section 3.3 restarts the window only when fuda itself
  sets something in motion.
- A CI-specific notification. Section 4.4 explains why the existing
  notifications cover it.
- New notification plumbing. Web Push (on `main`) carries the badge
  changes this document causes.

### Anti-goals

- fuda must not loop: rerun, fix and resolve requests are bounded and
  never repeated for the same state.
- fuda must not talk to a session the owner is in the middle of
  answering, or act on a pull request after the task was finished.

## 3. Detection

### 3.1 Where

Reactions run where a check is recorded: `Watcher.check` in
`internal/prwatch/watcher.go`. That covers the 30 second tick, the check
right after recording, and `Refresh` when the task detail is opened. The
watcher compares the previous stored reading with the new one, so a
reaction needs a change between two readings.

A reading with no previous reading (the first check after recording)
counts as a change from nothing: `conflicting` and `failing` react,
`passing` does not (no completion was seen, and the agent that just opened
the pull request is usually still in its turn). Rows that exist when this
ships keep their stored reading as the previous one; no migration seeds or
clears them. A pull request leaving draft is treated like a first reading,
so a draft that was already failing or conflicting reacts when it is
marked ready. (Builder's calls, settled while writing this document.)

### 3.2 Head commit

The check also reads the pull request's head commit (`headRefOid` in
`gh pr view --json`), stored on the pull request row. The rerun of 4.1 is
done once per head commit, so a push by the agent gets its own rerun. Fix
attempts are counted per pull request (4.1).

### 3.3 Watch window restarts

The watch window (`watch_until`, Preferences "PR watch minutes") is
restarted, as `LinkPullRequest` sets it, for:

- the pull request fuda just reacted to (rerun, fix request, conflict
  request), so the result of that reaction is seen;
- every other open agent pull request of the same project when fuda sees
  a pull request become merged: either the watcher reads `MERGED`, or
  "Merge and finish" merges it. GitHub recomputes mergeability lazily after
  main moves, so a single check right after the merge would often read
  `UNKNOWN`; a full window catches the later `CONFLICTING`.

A pull request merged outside fuda while nobody watched it is not noticed.
Opening the task detail (`Refresh`) still picks the conflict up.

A pull request with an outstanding fuda request (a fix or resolve request
whose outcome has not been seen yet, 4.1 and 4.3) stays watched past its
window until the outcome is seen, attention is raised, or its session is
finished, and at most 24 hours after the request. Otherwise an agent turn
longer than the window would leave the escalation of 4.1 and 4.3 unseen.
(Builder's call.)

When the window is 0 (watching off), no window is restarted and no
reactions happen, except through `Refresh`.

## 4. Reactions

All reactions apply only to an open, non-draft pull request owned by a
session of the task that is not finished, and only while the task is not
in a done or canceled category. Messages go through `Manager.Send`, which
resumes a stopped session's host. Every message fuda sends is written in
English, stated as coming from fuda, and names the pull request URL.

### 4.1 CI failing

When `checks` becomes `failing` for a head commit:

1. If fuda has not rerun this head commit yet, it reruns the failed jobs
   (`gh run rerun <run> --failed` for each failing GitHub Actions run of
   the head commit) and does nothing else. Non-Actions status contexts
   cannot be rerun; when there is nothing to rerun, step 2 follows at
   once. After a rerun fuda stores the reading's `checks` as `pending`,
   so the rerun's result is a change even when it finishes between two
   ticks. (Builder's call: a rerun call that returns has already moved
   the rollup to pending on GitHub, so an old failing reading right after
   it is not expected.)
2. If the rerun failed too (or nothing could be rerun), fuda sends the
   session a fix request: CI is failing on the pull request, look at
   `gh pr checks` and the failing logs, fix the cause, commit and push.
   This counts as one fix attempt for the pull request.
3. A push gives a new head commit, and the cycle starts again from 1.

Fix attempts are counted per pull request, not per head commit, since
every fix pushes a new head. After 2 fix attempts, the next head commit
still gets its rerun (step 1); if that fails too, fuda sends no request
and raises attention (4.5) with reason "CI failing".

fuda also records the head commit at the time of each fix request and the
time it was sent, and judges the agent's turn as in 4.3 (the session holds
a turn result after the request was delivered). If the head commit is
unchanged and two consecutive readings after the turn result are still
`failing` (checks that are still running do not count), the agent did not
push a fix. fuda raises attention with reason "CI failing" instead of
waiting out the hold of 3.3, and its task comment says that the turn ended
without a push, not that fix attempts ran out. A new head commit, or
`passing` or `none`, clears the record. (The two readings match 4.3; the
owner chose to keep them for CI although a lazy recomputation like the
mergeability one is not known for checks.)

### 4.2 CI passing

When `checks` becomes `passing` (from `pending` or `failing`), fuda sends
the session a short message: CI passed on the pull request, no action is
needed unless something is left to do. The fix attempt count of the pull
request is reset.

`none` (no checks) is not a completion and gets no reaction.

### 4.3 Conflict

When `mergeable` becomes `conflicting`, fuda sends the session a resolve
request: the pull request conflicts with its base branch, fetch and merge
`origin/<base>` (not rebase), resolve the conflicts, run the tests,
commit and push.

The request is sent once per conflict: not again while the pull request
stays `conflicting`. fuda records the head commit at the time of the
request and the time it was sent. The resolve turn has ended when the
session holds a turn result after the request was delivered (the first
owner message recorded at or after that time), so a turn that was already
running when the request was queued does not count. Then:

- head commit unchanged and two consecutive readings after the turn
  result are still `conflicting` (GitHub recomputes mergeability lazily):
  the agent did not push a fix. fuda raises attention (4.5) with reason
  "Conflict" instead of sending again;
- head commit changed: the agent pushed. The pull request is judged on
  the readings of the new head; still `conflicting` there counts as a
  second request, and a conflict after 2 requests on the pull request
  raises attention.

Leaving `conflicting` clears the record and the request count, so a later
conflict gets a new request. (The event-based turn end, the two readings
and the cap of 2 are builder's calls, matching the CI cap the owner
chose.)

### 4.4 Notification of results

The owner wanted to be notified of CI completion as well as the agent.
Every message of 4.1 to 4.3 starts an agent turn; when it ends the badge
becomes Your turn and the existing notification fires ("Your turn:
FUDA-12"), with fuda's message visible in the Agent tab. That is the
notification. No new kind is added.

A short turn must notify too. The owner chose to guarantee that for every
turn, not only fuda's. Web Push, merged before this was built, already
does: the server sees every badge change as events arrive (`pushDue` in
`internal/store/agent.go`), so working → your_turn notifies however short
the turn. No change is needed for it.

### 4.5 Attention: asking the owner

Giving up must notify even though the session is already idle (its last
turn ended and notified earlier). fuda therefore marks the session as
waiting for the owner, with a reason ("CI failing" or "Conflict"):

- The badge of a marked session is `needs_you` whatever its state (except
  `failed`, which stays `failed`), so the badge changes from your_turn to
  needs_you and the existing notification fires.
- The notification title and the Agent tab label use the reason instead
  of "Approval needed": `CI failing: FUDA-12`, `Conflict: FUDA-12`.
- fuda adds a task comment saying what it tried (reruns, fix attempts,
  conflict request, or a turn that ended without a push) and that it
  stopped.
- The mark is cleared when the owner sends the session a message or
  answers a request, and when the task is finished. Clearing it also
  resets the pull request's fix attempts and conflict record, so automatic
  reactions resume.
- While a session is marked, fuda sends it nothing.

### 4.6 Busy sessions

A message to a session that is running or waiting on a permission or
question is queued as today and taken at the next turn. fuda does not
interrupt. A session that is marked (4.5) gets nothing.

## 5. Visibility

- Each reaction appears in the session's conversation as the message fuda
  sent (or a host event for a rerun, which sends no message), so the
  Agent tab shows what happened.
- Reactions write no task activity, as status polling does not, except
  the comment of 4.5.

## 6. Left to the builder

- Where the reaction state lives (columns on `pull_requests` such as head
  SHA, rerun SHA, fix attempts, conflict request; a column on
  `agent_sessions` for the attention reason) and how the migration is
  numbered.
- How prwatch reaches the agent manager and gh rerun (an interface next to
  `PRChecker`), keeping the stub and unavailable implementations as
  no-ops.
- The exact wording of the messages to the agent.
- Tests: transitions table-driven over (previous reading, new reading,
  reaction state) → reaction, with fake gh and fake sender.
