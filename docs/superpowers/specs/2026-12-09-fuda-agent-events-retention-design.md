# Agent events retention design

`agent_events` holds the history of every agent session (tasks, project chats
and the help chat). Nothing deletes it, so the database and each `VACUUM INTO`
backup of `make deploy` grow without bound. The files of a session (spool, log)
already go after `[agent] log_retention`, but the rows do not. This design
adds a retention rule for the rows.

Out of scope: deleting event rows, compressing payloads (both were weighed
below), and the read side, which is already optimized (see
`2026-11-01-fuda-agent-tail-load-design.md`).

## How the owner uses it

When: once, to set how long the full output of finished sessions is kept. After
that nothing needs doing.

Where: Preferences, Server section, field "Agent output retention" next to
"Pull request watch".

Steps:

1. Open Preferences and find "Agent output retention". It shows a number of
   days, 90 by default.
2. Change the number and press Save. `0` turns the rule off, so nothing is
   ever omitted. The largest value is 3650.
3. From then on, once at server start and every hour, fuda looks at sessions
   that ended more than that many days ago (state stopped, failed or finished).
   In them it replaces long text with a short note and keeps everything else.
4. Opening such a session in the Agent tab still shows the whole conversation:
   what the owner said, which tools ran, whether each succeeded, and the
   short messages. Long agent messages, long tool results and long tool inputs
   show "Omitted after the retention period" in place of the text.

What it does not do: it never touches a session that is running, waiting for an
answer or idle, nor one that ended recently. It does not delete a session or
its rows, and the omitted text cannot be brought back (restore a backup for
that). It does not shrink the live database file at once: SQLite reuses the
freed pages, and the next backup (`VACUUM INTO`) is the smaller copy.

## Decisions

- Omit text, keep rows. The seven readers of `agent_events` payloads (needs
  attention badge, unanswered approval count, turn end, auto merge exclusion,
  first result, rewind candidates, background tasks) read structure and small
  keys, not long text, so they keep working. Deleting rows would break them for
  old sessions. Compressing would force every `json_extract` to change.
- Default 90 days, changeable in Preferences, `0` is off. These were chosen by
  the owner.
- The setting lives in the `settings` table like the pull request watch
  minutes, key `agent_events_retention_days`.

## Behavior

Eligible session: state `stopped`, `failed` or `finished`, whose last activity
(`finished_at`, else `updated_at`) is before `now` minus the retention, and
which has not been processed since that activity
(`events_omitted_at IS NULL OR events_omitted_at < last activity`). A session
that is resumed and ends again becomes eligible again after the retention.

For each event of an eligible session, only these are rewritten. A string is
replaced only when it is longer than 512 bytes, so short values stay readable.

| Event | Replaced |
| --- | --- |
| `assistant` | `message.content[]` of type `text` (`text`), `thinking` (`thinking`, `signature`), `tool_use` (every string in `input`) |
| `user` | `message.content[]` of type `tool_result` (`content`, a string or an array of text blocks) |
| `user`, `assistant` | top level `tool_use_result`, `wire_tool_inputs` |
| `host/shell` | `output` |

The replacement of a string is the note `[omitted after the retention period]`.
The Agent tab compares text against that exact note. Everything else, including
JSON structure, ids, `tool_use_id`, `is_error`, `uuid` and
`parent_tool_use_id`, stays.

Each session is processed in one transaction and then `events_omitted_at` is
set to now. The result of a run (sessions, events changed, bytes freed) is
logged at info level when something changed.

The runner is `agent.Manager.RunEventOmitter`, started next to
`RunFileCleaner` with the same hourly interval. It reads the setting on every
tick, so a change applies without a restart. The store takes `now` so tests do
not depend on the clock.

## Tests

- store: sessions that are running, idle, recent or older than the cutoff by
  state. Idempotent second run. A resumed session becomes eligible again.
  Bytes freed. Retention `0` does nothing.
- store: after omission the needs-attention badge, the unanswered approval
  count and rewind candidates give the same result.
- store: the setting round trip and its range check.
- server: PATCH and GET of `agent_events_retention_days`.
- web: the field saves, and the timeline shows the note for omitted text.

## Baseline before the rule ran

Measured on the newest production backup of 2026-12-09, taken at 23:26 UTC
(776,892,416 bytes, 189,671 pages), before any event was omitted. Compare a later backup against
these numbers to see the effect.

- `agent_events`: 209,287 rows, 552,028,772 bytes of `payload`, 172,750 pages
  (91.1% of the database). The two indexes add about 2%.
- By `source` and `type`, the largest are `claude`/`user` (53.1% of the payload
  bytes, 47,288 of 50,691 rows over 512 bytes) and `claude`/`assistant` (28.1%,
  72,115 of 81,993 rows over 512 bytes). Together they are about 81%, so the
  types and the 512 byte limit above cover most of the weight.
- Not covered: `system/init` (5.9%), `system/hook_response` (3.3%),
  `result/success` (2.1%) and smaller types, about 19% in total. Add them only
  if the database is still large after the first runs. `host/shell` is
  negligible.
- The 64 KiB rule of the sessions design keeps only a small part: `user` events
  over 64 KiB are about 7% of all payload bytes.

To measure again, open the newest `backups/milepost-*.db` (`backups/fuda-*.db` before the rename) with `sqlite3 -readonly`
and group `LENGTH(payload)` by `source, type`. Count pages per table with
`dbstat`.
