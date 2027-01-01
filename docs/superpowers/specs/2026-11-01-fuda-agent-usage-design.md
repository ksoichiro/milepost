# fuda: context and plan usage in the Agent tab

Date: 2026-11-01. Status: implemented.

This refines the agent sessions design
(`docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md`),
sections 4.2 (data model) and 4.8 (Agent tab), and wins where they differ.

## 1. Intent

The owner watches two numbers in Paseo and wants them in fuda's Agent tab:

- **Context usage of the conversation.** When it gets close to the limit
  (around 70 to 80 percent), the owner tells the agent to write down where
  it stands before auto compact runs, so nothing is lost in the summary.
- **Plan usage of the Max subscription, the 5-hour window and the weekly
  window, with their reset times.** Around 90 percent the owner decides
  whether to let the task go on or to stop it and keep the rest for other
  tasks.

Both feed a decision the owner makes while reading the conversation, so
they must be visible in the Agent tab without any click, also between
turns when the agent is idle.

## 2. Goals, non-goals, anti-goals

### Goals

- The Agent tab always shows context usage of the shown session and the
  account's 5-hour and weekly utilization, colored when they get high.
- Hovering (or tapping, on touch screens) shows the details: tokens used
  and the window size for context, the reset time for each plan window.
- Plan usage is the newest value fuda has seen from any session, of any
  task, because it belongs to the account, not to a session.

### Non-goals

- Predicting the exact auto-compact threshold. The percentage is of the
  model's context window. The owner's 70 to 80 percent rule already leaves
  room before compact.
- Notifications, history or charts of usage.
- Plan usage outside the Agent tab (task list, header). Revised in section
  7: a usage button now shows it on every screen.
- Fetching plan usage from anywhere but the CLIs themselves (no polling of
  an Anthropic API). Revised in section 7: a refresh runs the CLI once.

### Anti-goals

- A number that looks precise but is wrong. In particular the `usage` of a
  `result` event must not be used as context usage (section 3, item 2).
- A plan usage value shown as current after its window has reset.
- Storing every allowed `rate_limit_event` in the conversation.

## 3. Facts from the spike (2026-11-01)

Claude Code 2.1.316, `claude -p --model haiku --input-format stream-json
--output-format stream-json --verbose`, three turns in one process, clean
environment (the `CLAUDE_CODE_*` variables removed, as the host does).
Script and output: `.superpowers/spike/` (local only).

1. **`rate_limit_event` timing.** One event in three turns, right after
   the first `assistant` event of the first turn. None in turns 2 and 3.
   In claude's code the event is emitted by a listener on the rate limit
   state, so it comes once per process start and again when the limit
   information changes (utilization has two decimals). A change mid-run was
   not observed. Consequence: the last value fuda has can be old, and a
   session that runs long without a change sends nothing new, which is
   fine because nothing changed.
2. **`result.usage` is a sum over the turn.** In turn 2 (one Bash call,
   two API calls) `result.usage.cache_read_input_tokens` was 70,796 while
   the last `assistant` event said 39,120. The context in use is the input
   of the last API call: `input_tokens + cache_creation_input_tokens +
   cache_read_input_tokens` of the last `assistant` event's
   `message.usage`. This is what Claude Code itself shows.
3. **Window size.** `result.modelUsage.<model>.contextWindow` (1,000,000
   for every model in the sample) and `maxOutputTokens` are present in
   every `result`. `modelUsage` has one entry per model used in the turn
   (subagents may add others), keyed by model ID, which matches the
   `message.model` of the `assistant` events.
4. **`rate_limit_info` shape** (allowed):
   `{"status":"allowed","resetsAt":<unix s>,"rateLimitType":"five_hour",
   ...,"unifiedWindows":{"five_hour":{"utilization":0.08,"resetsAt":<unix
   s>,"status":"allowed"},"seven_day":{"utilization":0.5,"resetsAt":<unix
   s>,"status":"allowed"}}}`. `utilization` is a fraction (0.08 = 8%). A
   `seven_day_overage_included` window may also appear and is ignored.

## 4. Decisions

### 4.1 Context usage (computed in the browser)

No storage change: the events it needs are already stored.

- Numerator: from the newest `assistant` event of the shown session whose
  `parent_tool_use_id` is null (subagents have their own context), the sum
  `input_tokens + cache_creation_input_tokens + cache_read_input_tokens` of
  `message.usage`. Missing fields count as 0.
- Denominator: `contextWindow` of the `modelUsage` entry whose key equals
  that event's `message.model`, from the newest `result` event that has
  it (scanning back past results without `modelUsage`). If no entry
  matches, the largest `contextWindow` in that `result`.
- No `assistant` event yet: `Ctx —`. Tokens known but no window yet (the
  first turn is still running): `Ctx —`, the tooltip shows the token count.
- After compact the next `assistant` event is small again, so the value
  drops on its own.

### 4.2 Plan usage (stored on the session row)

Section 4.2 of the agent sessions design changes as follows.

- The host no longer drops `rate_limit_event` whose status is `allowed`.
  `stream.Keep` keeps every `rate_limit_event`, and the host numbers and
  sends it like any other kept line.
- `agent_sessions` gains three columns (new goose migration):
  `rate_limit` (TEXT, the `rate_limit_info` object as JSON, empty when
  none), `rate_limit_at` (TEXT timestamp, when the server received it,
  empty when none) and `rate_limit_seq` (INTEGER, the seq of the event the
  value came from, 0 when none).
- In `store.AppendAgentEvents`, an event of type `rate_limit_event` whose
  seq is greater than the session's `rate_limit_seq` and whose
  `rate_limit_info` has a `unifiedWindows` object replaces `rate_limit`
  (the whole object, no per-window merge), `rate_limit_at` and
  `rate_limit_seq`, in the same transaction. An event without
  `unifiedWindows` leaves the columns alone, so a bare rejection never
  hides the last known percentages. (Builder's call: claude builds
  `unifiedWindows` for every status from the same state, and the stored
  rejected fixture has it, but a real rejection was not observed.) The
  seq check makes a resent event a no-op, so a host retry cannot make an
  old value look newer than another session's.
- Whether the event is also inserted into `agent_events` depends on its
  status: `allowed` is not inserted (the conversation never needed it),
  anything else (`rejected`, `allowed_warning`, unknown) is inserted as
  today, so the timeline keeps showing a rejection. The skipped seq leaves
  a gap in `agent_events`; readers already ask for `seq > after`, so gaps
  are harmless.
- The host's starting seq (`LastSeq` of the host info) becomes the larger
  of `MAX(agent_events.seq)` and `rate_limit_seq`. Otherwise a new host
  after a restart would reuse the seq of a skipped allowed event, and the
  seq check above would ignore the next rate limit event.
- New endpoint `GET /api/v1/agent-sessions/rate-limit` (Huma, next to
  `/attention`). It returns the `rate_limit` of the session with the
  newest `rate_limit_at` across all sessions, mapped to:
  `{"received_at": <time>, "five_hour": {"utilization": 0.08,
  "resets_at": <time>, "status": "allowed"}, "seven_day": {...}}`, with a
  window set to null when the info lacks it, and `received_at` and both
  windows null when no session has one. Times are RFC 3339.
  `utilization` stays a fraction. Finished sessions count too: the newest
  value is the newest value.
- The rate limit columns are not part of `AgentSession` in the API: the
  endpoint is the only reader, so the per-session value is not exposed.

### 4.3 Agent tab

Approved layout: option C of
`.superpowers/brainstorm/76959-1793462032/content/usage-placement.html`
(local only). In words:

- The activity bar above the input box is shown in every session state,
  not only while `starting`, `running` or `requires_action`. Its left side
  is unchanged (spinner, text, Interrupt) and is empty in other states.
  Its right side shows three meters: `Ctx 74%`, `5h 92%`, `7d 41%`, each
  with a short bar under or beside the number.
- Colors: context yellow from 70%, red from 80%. 5h and 7d yellow from
  80%, red from 90%. Below that, the neutral text color. The color is on
  the text and the bar, not on the whole bar background.
- Tooltip on each meter: context "148,230 / 1,000,000 tokens", 5h and 7d
  "Resets 14:00" (today) or "Resets Thu 9:00" (later days), local time.
  The plan meters also say how old the value is ("Updated 12 min ago"),
  because the event is only sent on change. On touch screens a tap
  toggles the same text. Use a native `title` plus a small popover for
  tap, or one shared popover component, whichever fits the existing UI;
  the popover must be reachable by keyboard focus too.
- A plan window whose `resets_at` is in the past shows `5h —` (or `7d —`)
  with the tooltip "Reset at 14:00, no newer value yet". Anti-goal: never
  show the old percentage as current.
- No plan value at all: `5h —` and `7d —`, tooltip "No usage reported
  yet".
- The plan usage query is fetched when the Agent tab mounts, refetched when
  a turn ends (the existing `useRefetchOnTurnEnd` hook) and every 60
  seconds while the tab is open, so a value received by another task's
  session shows up. The expired-window check and "Updated … ago" (measured
  from `received_at`) use the browser clock and re-render at least once a
  minute (a minute ticker; the refetch alone does not re-render when the
  data is unchanged).
- The bar renders in every state including `finished` (the meters are
  useful when deciding whether to continue a finished session). The Agent
  tab only exists when the task has a session, so the "No agent session
  yet" state has no meters.
- Phone layout: the bar may wrap the meters to a second line; the numbers
  stay, the bars may shrink. Text stays English like the rest of the UI.

### 4.4 Testing

- Go: `stream.Keep` keeps allowed `rate_limit_event`. Store: an allowed
  event updates the session columns and is not inserted; a rejected one
  does both; one without `unifiedWindows` changes nothing; a resent one
  (same seq) does not move `rate_limit_at`; `LastSeq` includes
  `rate_limit_seq`; the endpoint returns the newest across sessions and
  nulls when none. Migration test as for earlier migrations.
- Web: unit tests for the context computation (subagent events ignored,
  window from the matching model, `—` cases) and for the meter colors and
  the expired-window rule. ActivityBar test that the bar shows meters in
  `idle` and `finished`. The existing fixtures in
  `internal/agent/stream/testdata` cover the event shapes.
- OpenAPI is regenerated (`make ci` runs `openapi-check`).

## 5. What the owner decided

- Placement: option C (the activity bar, made permanent), with details in
  a tooltip.
- Context usage computed the way Claude Code does it.
- Plan usage: only the newest value kept on the session row, and the
  newest value from any session shown.
- Thresholds: roughly 70 to 80% for context, about 90% for plan usage
  (exact color thresholds in 4.3 are the builder's reading of that).

## 6. Left to the builder

- Exact bar size, spacing and the popover component.
- Names of the Go and TypeScript identifiers and of the migration file.
- Whether the context computation lives in `timeline.ts` or a new module.

## 7. Usage from any screen (added 2026-11-12)

The owner decides whether to run a task from how much of each plan is left,
and used to open the Claude and Codex usage pages for that. Sections 2 and 3
kept the numbers in the Agent tab and in the session stream only, so a
backend with no running session showed an old value or a dash. This section
revises those two non-goals.

- **Where.** A usage button sits in the footer of the rail (desktop) and in
  the top bar (phone, and desktop while the rail is hidden). It opens a
  popover with the 5-hour and weekly windows of Claude Code and Codex: the
  same percentages, colors (80% yellow, 90% red) and "Resets / Updated"
  details as the Agent tab meters.
- **Always visible (added 2026-12-01).** The owner should not have to click to
  see the numbers. The button itself shows them, read from the stored value
  (`GET .../rate-limit`, which never runs a CLI): in the full rail, under the
  "Usage" label, one row per backend (Claude, Codex) with a bar, the 5h
  percent and its reset time as `HH:MM` (no weekday, a 5h window ends within five
  hours; blank when there is no value), no 7d, so the item stays two short rows; in the icon
  rail (768 to 1023px, or a collapsed rail) and in the
  phone top bar, a corner badge on the gauge icon with the 5h number of one
  backend. That backend is the one the next auto start would use
  (`AutoStartStatus.Backend`, so it follows a fallback), else the "Agent
  backend" setting, else Claude Code. The badge is yellow from 80% and red from
  90%, and shows a dash when there is no value or the window has reset.
  Clicking still opens the popover with the details and Refresh.
- **When it fetches.** While the button is mounted: the stored value, then
  every 60 seconds like the Agent tab. The popover reads the same query, so it
  adds no request. Only Refresh runs a CLI, and only when pressed.
- **Refresh.** The popover has a Refresh button. It asks the server to read
  the usage from each CLI now: `POST /api/v1/agent-sessions/rate-limit/refresh?backend=`.
  Codex: `codex app-server`, `initialize`, then `account/rateLimits/read`, no
  thread, nothing spent. Claude: one `claude -p` run with no tools, no MCP and
  the prompt "Reply with OK."; the first `rate_limit_event` it prints is read
  and the process ended. This spends a little Claude usage, which the popover
  says.
- **Storage.** The result is kept in `agent_rate_limit_snapshots`, one row
  per backend, in the same `rate_limit_info` shape as a session's. The usage
  read (`LatestAgentRateLimit`) returns the newer of that and the sessions'
  own value, so auto start and Refine, which read the same value, see a
  refresh too.
- **Failures.** A CLI that is not installed answers 503 and one that cannot be
  run, is not signed in or reports no window answers 502. The popover shows
  the reason under that backend and keeps the stored value.
- Still out of scope: live updates, history, charts, notifications.

### 7.1 Usage per runner (added 2027-01-01)

Each runner signs in to its own accounts, so there is one usage per runner and
backend. The API read and refreshed `local` only. On a server whose work all
runs on other machines, every number on the screens was therefore a dash.

- **API.** `GET .../rate-limit` and `POST .../rate-limit/refresh` take
  `runner_id`, `local` when it is left out. An unknown runner answers 404. A
  refresh of `local` runs the CLI directly as before. For another runner it is a
  `probe.usage` job pinned to that runner, and the request waits for it up to 90
  seconds, then cancels the job. A runner that is not online or has no such CLI
  answers 503 at once, with its name and the reason, and leaves no job waiting.
  A probe that fails answers 502 with the reason. The stored value is kept in
  all of these cases.
- **Popover.** With a runner besides the server's own machine, it has one part
  per runner: the name, "Offline since 14:02" or the like while it is not
  online, and the windows of the CLIs it has. A CLI that is missing is one line
  of text. With the server's own machine alone, no name shows and the popover is
  as before.
- **Refresh** asks every runner that is online, for each CLI it has. A failure
  shows under that backend of that runner and does not stop the others.
- **Always visible part.** The rail rows and the badge show one runner: the first
  one online in the default runners (Preferences, "Runners"), the first of the
  list when none is online, and `local` when the list is empty. The tooltip
  names it unless it is `local`. The owner chose this from screenshots over the
  highest 5h value of all runners, which turns red for a runner that is not going
  to be used. The auto start status follows the same runner. An auto start
  itself still looks at the runner that would do the work.
- **Agent tab and Start agent.** The meters show the runner of the session. The
  warning in the dialog is about the runner selected there.

**How the owner uses it.** Before starting work, look at the rail (or the badge
on a phone) to see what is left on the machine that does most of it. To compare
machines, or when the number is a dash or old, press "Usage" and read the part of
each machine. "Refresh" reads them all again, which spends a little Claude usage
on each. A machine that is offline keeps its last value, with the time of it, and
needs nothing: wake it and press "Refresh" for a new one. Close the popover with
Escape or a click outside. If the rail shows the wrong machine, change the order
of the default runners. That also changes where work without a repository runs.
