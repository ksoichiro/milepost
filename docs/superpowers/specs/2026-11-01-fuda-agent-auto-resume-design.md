# fuda agent auto resume: continuing a session after the usage limit resets

Status: approved in conversation on 2026-11-01. Refines the agent sessions
design (`2026-10-31-fuda-agent-sessions-design.md`), the agent
notifications design (`2026-10-31-fuda-agent-notifications-design.md`) and
reuses the working limit and ordering of the agent auto start design
(`2026-11-01-fuda-agent-auto-start-design.md`). Those documents win where
this one is silent.

## 1. Intent

Agents run on a claude.ai sign-in (Max plan) whose overage is disabled, so
when the account hits its usage limit the turn ends in an error and the
agent stops. Claude Code in a terminal waits for the reset and goes on.
Paseo (up to v0.13.0 at least) and fuda today leave the agent stopped. A
limit hit at night then wastes the rest of the night: the owner finds the
session waiting in the morning although the limit reset hours earlier.

fuda should notice the limit, remember when it resets, and continue the
conversation by itself after the reset, without the owner.

## 2. Goals, non-goals, anti-goals

### Goals

- A session whose turn ended on the usage limit gets a resume time: the
  reset time plus a margin.
- At the resume time the server sends a fixed message to the session, so
  the agent continues where it stopped.
- Sessions waiting for a resume start again in the order of the Priority
  view and only while fewer than the auto start's "at most N agents
  working" are working. The rest wait for a free slot.
- The resume survives a server restart.
- The owner sees that a session waits for the limit, and until when, in
  the Agent tab and the task list, and can cancel the resume.
- A browser notification when a session stops on the limit and when it is
  resumed.
- A setting turns the feature off.

### Non-goals

- Retrying refine after a usage limit. Refine design 4.6 decided against
  automatic retries. A change there is a separate task.
- Showing `rate_limit_event` items in the conversation timeline.
- Restarting the auto start scheduler after its usage limit stop (auto
  start design 3.6). Auto start still stops for the rest of the window
  occurrence. Only sessions that were running are resumed.
- A "Resume now" button. Sending any message does that already.
- CLI commands or MCP tools.

### Anti-goals

- Resending the owner's last message. The limit often hits in the middle
  of a tool loop, and repeating the first instruction would restart the
  work (owner's decision: a fixed message instead).
- Every waiting session resuming at the same moment. They share one reset
  time and would use up the fresh window at once.
- A resume loop: a session resumed again and again into the same limit.
- A session the owner took over (sent a message, finished, stopped) being
  resumed behind their back.

## 3. Constraints

- No real stream of an agent hitting the limit has been captured. The
  production database holds no `rate_limit_event` with status `rejected`.
  The only capture is refine's (`internal/refine/testdata/usage-limit.json`,
  `claude -p --output-format json`): a `result` with `is_error: true`,
  `terminal_reason: "api_error"` and the text
  `Claude usage limit reached|resets at 3pm (Asia/Tokyo)`. The fixture
  `internal/agent/stream/testdata/rate_limit_rejected.jsonl` is written by
  hand. The design therefore reads both sources (4.1).
- The expected sequence, not yet observed: a `rate_limit_event` with
  `rate_limit_info.status: "rejected"`, then a `result` with `is_error`,
  after which the session is `idle` and its claude process stays alive.
  If the process exits instead, the session becomes `stopped` or `failed`,
  and a resume still works through the Continue path (4.4).
- Only `fuda server run` opens SQLite. Business rules live in
  `internal/store` inside transactions.
- `config.Load` rejects unknown keys. `auto_resume` becomes a known key of
  `[agent]`.

## 4. Decisions

### 4.1 Detecting the limit and the resume time

The store already sees every appended event (`AppendAgentEvents`), so the
detection lives there, in the same transaction.

- A `claude` event of type `rate_limit_event` whose
  `rate_limit_info.status` is `rejected` sets the resume time to
  `rate_limit_info.resetsAt` (Unix seconds, possibly fractional) plus the
  margin. The top level `resetsAt` is used, not one of `unifiedWindows`,
  because it belongs to the window that rejected (`rateLimitType`).
- A `claude` event of type `result` or `result/*` with `is_error: true`
  whose `result` text contains `usage limit` sets the resume time when
  none is set yet. The time comes from `resets at <time> (<IANA zone>)` in
  the text (`3pm`, `3:30pm`, `15:00`): the first such time in that zone
  after the event's time. Text that cannot be parsed sets no resume time,
  and the session stays a plain Your turn.
- The margin is 3 minutes, for clock skew between the server and
  Anthropic (owner's decision: "a few minutes"). A reset time already in
  the past gives now plus the margin.
- When auto resume is off (4.8), nothing is recorded.

### 4.2 What is stored

`agent_sessions` gets two columns (new migration):

- `resume_at` (RFC 3339 text, empty when no resume is pending).
- `resume_count` (integer, default 0): auto resumes since the last turn
  that ended without an error.

A pending resume is cleared (empty `resume_at`) when:

- an `owner` event of type `user` or `control_response` is appended (the
  owner took over, or the resumer's own message went in, see below),
- a `result` event without an error is appended (the turn went on after
  all, so it did not stop on the limit),
- the session becomes `finished`,
- the owner stops or interrupts the session,
- the owner cancels it (4.6),
- the resumer sends its message (4.3).

`resume_count` only goes up in the resumer (4.3) and only goes back to 0
on a `result` without an error, on the owner's cancel, when the resumer
gives up after the maximum (so a later limit hit gets a fresh budget), or
when a new session starts on the task (4.3). Owner messages do
not touch it. The host records every stdin write as an `owner` `user`
event without an actor, so the resumer's message cannot be told apart
from the owner's, and resetting on owner messages would keep the count at
1 forever. A turn the owner starts that hits the limit again does not
raise the count either, since only the resumer raises it.

A host exit after the idle timeout (state `stopped`) does not clear the
resume: the seven day window can be days away, longer than the 12 hour
idle timeout. A session that becomes `failed` (its process ended in the
middle of a turn) keeps the resume as well.

### 4.3 The resumer

A loop in the server, next to the auto start scheduler. It wakes when the
server starts, then once a minute.

On each wake, while auto resume is on and agent sessions are available
(sessions design 4.14):

1. Read the sessions whose `resume_at` is at or before now, ordered as the
   auto start candidates are: by the task's priority (P0 to P3, then none),
   then rank, then display ID.
2. For each one, while fewer than `max_working` of the auto start settings
   are working (`starting` or `running`, auto start design 3.2), resume it.
   This applies whether auto start is on or off and inside or outside its
   windows (owner's decision). Sessions that do not fit keep `resume_at`
   and are tried on a later wake, so a slot freed by any session lets the
   next one go.

Auto start reserves a slot for each pending resume whose `resume_at` is at
most three minutes away. More distant resumes do not reserve slots. Auto start
counts these reservations alongside working sessions when applying the limit.
The settings status shows working sessions and reservations separately. Auto
start and auto resume serialize slot allocation through the resume send, so a
new start cannot take the slot while a resume is being claimed.

Resuming a session:

1. In one store transaction: check that `resume_at` is still due and that
   the session is `idle`, `stopped` or `failed`, clear it, and increase
   `resume_count`. A due session in any other state (`starting`,
   `running`, `requires_action`, `finished`) has its `resume_at` cleared
   without a message: it is either working again or done. When `resume_count` would exceed 3,
   clear `resume_at` without resuming and add the task comment
   `Auto resume stopped: the usage limit was hit 3 times in a row.`
2. Send the message
   `The usage limit has reset. Continue where you left off.`
   through the manager's `Send`, the same path as an owner message. It
   starts a host with `--resume` when the session has none (sessions
   design 4.7). The text is English: Claude goes on in the conversation's
   language anyway (owner's decision).
3. If `Send` fails (for example the worktree is gone), add the task comment
   `Auto resume failed: <reason>` and do not retry.
   If `Send` failed because the server is shutting down, the claim is put
   back instead (`resume_at` restored, `resume_count` decreased) and no
   comment is added.

The resumer waits 90 seconds after the server starts before its first tick:
the manager treats every session as having a live host for 60 seconds and
sweeps every 30 seconds, and a message sent before that sweep would be queued
to a dead host and lost.

A resume is only taken for the task's newest session that is not
`finished`. For an older one, `resume_at` is cleared without a message.
Starting a new session on a task clears `resume_at` and `resume_count` of
the task's other sessions.

Writes by the resumer carry the actor `fuda-auto-resume`. The message
event is recorded as other owner messages are, so it shows in the
timeline as the owner's message.

Like the auto start loop, a wake with a due session that waits for a slot
logs that at info level once per session, not every minute.

### 4.4 Sessions without a live host

`Send` already resumes a session whose host is gone, including `stopped`
and `failed` ones. A `finished` session never has a pending resume (4.2).
So a session whose claude ended while it waited is resumed the same way.

### 4.5 API

- The agent session object (`GET .../agent-sessions/{id}` and the session
  list of a task) gains `resume_at` (RFC 3339 or null).
- Each item of `GET /api/v1/agent-sessions/attention` gains `resume_at`
  (RFC 3339 or null) of that session.
- The task list item gains `agent_resume_at` (RFC 3339 or null), next to
  `agent_state`, for the session `agent_state` describes.
- `DELETE /api/v1/agent-sessions/{id}/auto-resume` cancels a pending
  resume: 204, also when none was pending. 404 for an unknown session.
  It records no event. It wakes the session's subscribers so open Agent
  tabs update.

The badge stays `your_turn` while a resume is pending, since the agent is
not working (owner's decision). A `failed` session with a pending resume
keeps its `failed` badge. The card of 4.6 and the time of 4.7 show for it
too, since they follow `resume_at`, not the badge. Its notification stays
the existing `Failed` one (4.9 changes only `your_turn`).

### 4.6 Agent tab

While the shown session has a pending resume, a card sits at the end of
the timeline, where permission and question cards go:

- Title `Usage limit reached`.
- `Resumes automatically at 15:03 (in 1 h 42 min).` The time is in the
  browser's zone, with the date when it is not today.
- After `resume_at` has passed while the session still waits for a slot:
  `Waiting for a free slot (1 of 1 working).` The numbers come from
  `GET /api/v1/settings` (`agent_auto_start.max_working`) and the working
  count the auto start status already returns. When those cannot be read,
  just `Waiting for a free slot.`
- Button `Cancel auto-resume`, which calls the DELETE of 4.5. The card then
  disappears and the session is a plain Your turn.

The toolbar state label is unchanged (`Your turn`).

### 4.7 Task list

The badge stays `Your turn`. Next to it, `⏱ 15:03` with the resume time,
or `⏱ 11/3 15:03` when it is not today, with the full date and time as a
tooltip. Rows without a pending resume are unchanged.

### 4.8 Setting

The effective value is the first one set of:

1. the stored server setting `agent_auto_resume` (Preferences),
2. `FUDA_AGENT_AUTO_RESUME`, else `[agent] auto_resume` in `config.toml`,
3. `true`.

`GET /api/v1/settings` gains `agent_auto_resume` (bool or null) and
`agent_auto_resume_default` (the config value). `PATCH` accepts
`agent_auto_resume` (bool). A stored value is not cleared through the API:
the toggle always saves one, and a JSON null cannot be told apart from an
absent field there. No probe.

Preferences, "Server" section: a toggle `Resume agents after the usage
limit resets`, next to the Agent defaults, saved like the other server
settings.

Turning it off stops the resumer from sending and from recording new
resume times. Pending resumes stay stored, so turning it on again lets
them go. While it is off, the Agent tab card and the list time are not
shown.

### 4.9 Notifications

Notifications are Web Push messages the server sends on badge transitions
(`2026-11-01-fuda-web-push-design.md`, which replaced the polling of the
notifications design). That transition check and the payload change in
two places. Both use `resume_at` of the attention item.

- A change to `your_turn` with `resume_at` set is announced as
  `Usage limit: FUDA-102`, with the body `<title> · resumes at 15:03`,
  instead of `Your turn: FUDA-102`. If the session reached `your_turn`
  before `resume_at` appeared (the `result` came before the time was
  known), the later appearance of `resume_at` is announced once more as
  `Usage limit`. Only one notification per resume time. Times are in the
  server's zone, since the server builds the text.
- When the resumer's message was delivered (4.3), the resumer announces
  `Resumed: FUDA-102` with the task title as the body, through a store call
  made after `Send` succeeded. The claim itself does not notify, since
  the message may still fail. Its own write clears `resume_at` before the
  session turns `working`, so this is not found by comparing badges. Other
  changes to `working` stay silent.

### 4.10 Sign-in failure

Added with the retry for a backend that is not signed in. A session whose
turn ends in a sign-in error (the claude login expired or missing, a Codex
`401 Unauthorized`) is resumed like one stopped on the usage limit, but there
is no reset time to wait for, so the resumer retries on a fixed interval.

- Detection: the same `result` events as 4.1, an `is_error` result whose text
  `internal/signin` recognizes (`failed to authenticate`, `claude auth login`,
  `setup-token`, `not logged in`, `401 unauthorized`). It is checked before the
  usage limit text, because the expired login text contains "limit". With auto
  resume off nothing is recorded (4.8).
- Stored: `resume_at` is the event time plus 15 minutes, and two columns record
  the cause. `resume_kind` is `usage_limit` or `sign_in`. `sign_in_since` is the
  time of the first failure in the current run. A later failure keeps
  `sign_in_since`, since the resumer's own message is an owner event and cannot
  be told from the owner's. It is cleared by a `result` without an error, the
  owner's cancel, and a new session on the task, like `resume_count`.
- Resuming: the same transaction as 4.3, but `resume_count` is not used. The
  message is `Sign-in was restored. Continue where you left off.` If the sign-in
  is still missing, the turn ends at once with the same error and the next retry
  is scheduled. Auto start counts a session that ended this way as no failure
  (auto start fallback design 2.6). The retries stop 24 hours after `sign_in_since`: `resume_at` is
  cleared without a message and the task gets the comment
  `Auto resume stopped: the sign-in was not restored within 24 hours.`
- Display: the API has `resume_kind` on the session and the attention item.
  The Agent tab card reads `Not signed in` and `Retries automatically at ...`,
  and the push notification reads `Not signed in: <display ID>` with
  `<title> · retries at 15:03`. The task list is unchanged.
- Start failed on the sign-in: a start that fails before claude's `system/init`
  (`failStart`) removes the worktree and has no conversation to continue. When
  the failure text (the host's exit message and the log tail) is a sign-in
  failure, `failStart` marks the task session `failed` and records the same
  `resume_at` and `resume_kind = sign_in`, so a `failed` badge and a retry time
  go together (4.5). Chats and a setting that is off record nothing. The
  resumer starts a new session instead of sending a message: a candidate with
  `Restart` set (state `failed`, no `system/init`, kind `sign_in`) is started
  again with `Manager.Start` from the stored backend, model, effort, mode,
  prompt, trigger and actor, in a fresh worktree. The base branch is not kept
  with a session, so a restart is cut from `origin/HEAD` (a scheduled start
  picks its prerequisite branch again). The new session clears the old one's
  retry like any new session on the task. If it fails on the sign-in again it
  schedules the next retry itself. `sign_in_since` is the creation time of the
  oldest session in the unbroken run of such failures, so the 24 hour stop
  counts from the first one. A successful restart gets a comment naming the new
  session ("Auto resume started agent session ... again after the sign-in failure.") A repeated
  sign-in failure is only logged (a comment every 15 minutes would bury the
  task), any other failure gets `Auto resume failed: <reason>`. Auto start
  counts the failed `Start` as before (the 3 in a row backstop stays).
- Production check: the owner could not recall such a failure, and the
  production database cannot be read from an agent sandbox. Searching the task
  comments on 2026-11-10 found no `Start failed:` with sign-in text. The path
  is built on the structure (claude emits `system/init` only after the first
  message), not on an observed case.

## 5. Testing

- Store: a rejected `rate_limit_event` sets `resume_at` to `resetsAt` plus
  3 minutes. A limit `result` text sets it when unset, for `3pm`, `3:30pm`
  and `15:00` with a zone, rolling over to the next day. Unparsable text
  sets nothing. Each clearing rule of 4.2. `resume_count` resets.
  Auto resume off records nothing.
- Resumer, with a fake clock and fake manager: only due sessions, priority
  order, the working limit, a freed slot on the next wake, the third
  resume in a row stopping with a comment, a `Send` error giving a comment,
  setting off sending nothing.
- Server: the new fields, the DELETE endpoint, settings round trip and
  precedence.
- Config: `auto_resume` from file and environment.
- Web: the card in its three forms and Cancel, the list time today and on
  another day, the Preferences toggle.
- Sign-in (4.10): the detection for claude and Codex text, `sign_in_since` kept
  across retries, the 24 hour stop, the count not applying, and the cancel not
  being undone by a shutdown restore.
- Start failed on the sign-in (4.10): `stubclaude` `STUB-SIGNIN` exits before
  `system/init` with the login text. The store records the retry only for a
  task session with auto resume on, `DueAgentResumes` marks it `Restart`, the
  resumer starts instead of sending, and a repeated failure stays quiet.
- Push: the two notifications and the single `Usage limit`
  notification when `resume_at` arrives late.
- `stubclaude` gains a mode that emits a rejected `rate_limit_event` and a
  limit `result`, so an end to end test can watch a resume.

## 6. What the owner decided

- Resume with a fixed English message, not by resending the owner's last
  message.
- Use the auto start's working limit and the Priority view order for
  resumes, whether auto start is on or not.
- Show the wait as Your turn, not a new state.
- Agent tab: a card at the end of the timeline with the time and a cancel
  button (mock A). Task list: the badge as is with the time next to it
  (mock A).
- Notify on the limit and on the resume.
- Persist the resume across restarts. Provide a setting to turn it off.
- Add a margin of a few minutes to the reset time.

## 7. Left to the builder (calls made while writing)

- The margin of 3 minutes and the limit of 3 resumes in a row.
- Reading both the rejected `rate_limit_event` and the `result` text,
  since the real sequence is unknown.
- The top level `resetsAt` rather than a `unifiedWindows` entry.
- Clearing on the owner's Stop but not on an idle timeout exit.
- Clearing on a `result` without an error and on any owner input, and
  sending only to `idle`, `stopped` or `failed` sessions, in case a
  rejected event turns out not to end the turn.
- `resume_count` going back to 0 only on a successful turn or a cancel,
  because the resumer's message is stored like an owner message.
- A `failed` session keeping both its badge and its resume.
- The Preferences toggle in addition to the config key and environment
  variable.
- Off means nothing is recorded and nothing is shown, but pending resumes
  are kept.
- The actor name `fuda-auto-resume` and the comment texts.
- Where the resumer lives (a package next to `internal/autostart` or inside
  it) and how it shares the ordering query with `AutoStartCandidates`.
- The config default of `auto_resume` is also written to the settings table
  (row `agent_auto_resume_default`) at every start, so SQL can hide resume
  times while the feature is off in one place. The config file and the
  environment variable still decide the value the server runs with.
- The Preferences toggle saves on change, with no Save button, like the other
  checkboxes in Preferences.
