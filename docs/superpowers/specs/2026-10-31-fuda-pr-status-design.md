# fuda pull request status: watching recorded PRs on GitHub

Status: approved in conversation on 2026-10-31. Extends the pull requests
design (`2026-10-30-fuda-pull-requests-design.md`), which listed PR status
as a non-goal "wanted later if cheap", and reuses the `gh pr view` call of
the agent sessions design (`2026-10-31-fuda-agent-sessions-design.md`
4.10). Those documents win where this one is silent.

## 1. Intent

An agent records a pull request on its task (`link_pull_request`), and
from then on the owner wants to see, inside fuda, what that PR is doing on
GitHub: still open, CI failing, merged. Paseo already shows this next to
its agents. In fuda the task detail only shows the PR number, and the task
list shows nothing, so the owner has to open GitHub to learn whether an
agent's PR needs them.

This stores the last known GitHub status of every recorded PR, keeps it
fresh for a while after the PR is recorded (that is when CI runs and the
owner is waiting), and shows it with the PR number in the task list and
the task detail.

## 2. Goals, non-goals, anti-goals

### Goals

- For a set time after a PR is recorded, fuda checks it on GitHub every
  30 seconds without anyone asking.
- The status shown covers the PR state (open, draft, merged, closed), the
  CI checks (passing, failing, pending, none) and mergeability (mergeable,
  conflicting, still computing).
- The task list shows every PR of a task with its number and a compact
  status. The task detail shows the same plus the status in words.
- The watch time is set in Preferences, "Server" section. Default 30
  minutes.
- A PR past its watch time is checked again when its task detail is
  opened.

### Non-goals

- Reacting to a status change: no status change of the task, nothing done
  to the agent session, no notification. A merge is shown, nothing more.
  This may come later.
- Filtering or searching by PR status (`pr:open` and the like).
- A manual refresh button.
- Changing the PR remove button. It stays with its existing confirmation.
- A way to record a PR from the web UI.
- Hosts other than GitHub (gh only knows GitHub).

### Anti-goals

- GitHub calls on ordinary reads: listing tasks, `get_task` from MCP or
  `fuda task show` never run gh. Only the watcher and the explicit refresh
  call (4.4) do.
- A status that looks fresh but is not. A stale status always shows when
  it was checked.
- Task activity noise or `updated_at` churn from status checks. A check is
  not an edit of the task.

## 3. Constraints

- gh is already resolved and run with the owner's login environment
  (`newGitHub` in `internal/cli/server_agent.go`). Use that same client.
  When gh is unavailable, nothing is fetched and PRs show no status. The
  agent stub (on in every preview and in the e2e server) uses canned
  statuses instead (4.9).
- Only `fuda server run` opens SQLite (AGENTS.md). The watcher runs in the
  server process.
- Business rules live in `internal/store` inside transactions.

## 4. Decisions

### 4.1 What is stored

New nullable columns on `pull_requests`:

| column | values |
|---|---|
| `state` | `OPEN`, `CLOSED`, `MERGED` (gh's values) |
| `is_draft` | 0/1 |
| `checks` | `passing`, `failing`, `pending`, `none` |
| `mergeable` | `MERGEABLE`, `CONFLICTING`, `UNKNOWN` (gh's values) |
| `checked_at` | time of the last successful check |
| `watch_until` | end of the automatic watch, NULL when not watched |

All status columns are NULL until the first successful check. `checks`
uses the rollup rule of `ghView.status` in `internal/agent/github.go`:
any failing check makes it `failing`, otherwise any unfinished one makes
it `pending`, otherwise `passing`, and an empty rollup is `none`.

When a check was rerun, the rollup lists the old attempt and the new one.
Only the newest attempt of each check (same type, workflow and name or
context, by `startedAt`) counts, so a failure that a rerun fixed no longer
makes the pull request `failing` or adds its run to `failed_runs`. Entries
without a name count on their own.

Status writes do not add activity rows and do not touch the task's
`updated_at` (so `expected_updated_at` edits are not rejected by a
background check). They are not part of the JSON export: they are a cache
of GitHub, and import leaves them NULL.

### 4.2 The GitHub call

`agent.GitHub` gains a way to return the separate fields of 4.1, built on
the existing `gh pr view <url> --json ...` call with `isDraft` added. The
existing `View`/`PRStatus` behavior used by Merge and finish does not
change (both can come from one parse of the same output). `ErrNotFound`
keeps its meaning (gh says there is no such PR).

### 4.3 The watch

- Recording a PR (`POST /api/v1/tasks/{id}/pull-requests`, both a new
  record and a repeat of the same URL) sets `watch_until` to now plus the
  watch time, and checks the PR once right away, in the background so the
  link call does not wait on gh. A repeat record restarts the watch.
- With the watch time set to 0, `watch_until` stays NULL but the one
  check at record time still happens, so the number gets a status.
- A server-side loop runs every 30 seconds and checks each PR whose
  `watch_until` is in the future, one at a time.
- A PR found `MERGED` or `CLOSED` stops being watched (`watch_until` set
  to NULL). So does a PR gh reports as not found.
- A failed check (gh error, timeout) keeps the previous status and the
  watch, and is logged. It is retried on the next tick.
- `watch_until` is stored, so a server restart resumes the watches that
  have time left.
- Changing the watch time affects PRs recorded afterwards. Running watches
  keep their end time.
- The interval (30 seconds) is a constant, not a setting.

### 4.4 Refresh when the detail opens

`POST /api/v1/tasks/{id}/pull-requests/refresh` checks the task's PRs that
are not being watched, are not `MERGED`, and were not checked in the last
30 seconds, waits for the checks, and returns the task detail. The web UI
calls it once when a task detail opens (not on every refetch). gh
failures do not fail the call: the detail comes back with the old
values. The same skip rules mean a repeated open does not run gh again.

Watched PRs are skipped because the loop keeps them fresh. `CLOSED` PRs
are refreshed because a closed PR can be reopened. `MERGED` is final.

### 4.5 The setting

A server setting "pull request watch" in minutes, stored in the existing
`settings` table. Default 30 when unset, range 0 to 240, 0 meaning no
automatic watch (4.3). It is read and written through the existing
`GET`/`PATCH /api/v1/settings`.

The PATCH body becomes partial: each field is optional and an absent
field keeps its value. Saving the watch time must not run the refine
model probe. Out of range is 422.

### 4.6 API shape

`PullRequest` (in `TaskDetail.pull_requests`) gains `state`, `is_draft`,
`checks`, `mergeable`, `checked_at`, `watch_until` (all null until known)
and a computed `watching` (true while `watch_until` is in the future).

`Task` (the list row) gains a compact list of the task's PRs, oldest
first, each with `number`, `url`, `state`, `is_draft`, `checks`,
`mergeable`, `checked_at` and `watching`. It is loaded for the listed tasks only (one
query per page, not one per task) and must not use the JSON name
`pull_requests`, which `TaskDetail` already uses for the full records.

### 4.7 Web UI

Icons are lucide's: `GitPullRequest` (open), `GitPullRequestDraft`
(draft), `GitMerge` (merged), `GitPullRequestClosed` (closed). The icon
color shows the PR state: green open, gray draft, purple merged, red
closed. The CI mark is ✓ passing (green), ✗ failing (red), ● pending
(amber), nothing for `none`. Merged and closed PRs show no CI mark and no
mergeability.

**Task list row.** After the agent badge, before the parent and priority:
for each PR, the state icon, `#<number>`, and the CI mark. A PR never
checked shows the number alone. Hovering shows a title such as
"#43 Open · Checks failing · Mergeable · checked 2h ago", so a status
past its watch still says how old it is (anti-goal 2). Clicking the number opens the PR
on GitHub in a new tab and does not select or open the row. Conflicts are
not shown in the row. On a phone the PRs go on the row's second line.

**Task detail, Pull requests section.** Each existing row gains, after the
number: the state icon before `#<number>`, then the status in words, for
example "Open · ✗ Checks failing · Mergeable" or
"Draft · ● Checks pending · Conflicts" (`UNKNOWN` mergeability reads
"Checking mergeability"), then the time: "Watching, checked 20 s ago"
while watched, "checked 2 h ago" otherwise. A PR never checked reads
"Status unknown". The rest of the row (repo, branch, agent, Open agent
session, remove with its confirmation) does not change.

**Polling.** While any task in the list has a watched PR, the list
refetches at the agent interval (10 seconds, `taskListAgentRefreshMs`).
The detail refetches at the same interval while any of its PRs is watched.

**Preferences, Server.** A "Pull request watch" field in minutes with a
hint: "After a pull request is recorded, fuda checks its status on GitHub
every 30 seconds for this long. 0 turns watching off. Up to 240." Saving
it does not show the refine "Checking…" state.

### 4.8 CLI and MCP

`fuda task show` and the MCP task rendering add the status to each PR
line in words, with when it was checked, for example
"open, checks failing, mergeable (checked 2026-10-31 21:40)". Nothing is
added for a PR never checked. No new commands or tools.

### 4.9 Stub mode

Previews (`internal/preview/start.go`) and the e2e server
(`web/e2e/global-setup.ts`) run with `FUDA_AGENT_STUB=1`, where gh is
replaced by `agent.NotFoundGitHub`. So that the owner can try this in a
preview and e2e can cover it, the stub answers the status call of 4.2
with a canned status chosen by the last digit of the PR number:

| last digit | status |
|---|---|
| 1, 0 | open, checks passing, mergeable |
| 2 | open, checks failing, mergeable |
| 3 | open, checks pending, mergeability unknown |
| 4 | draft, checks pending, conflicting |
| 5 | open, no checks, conflicting |
| 6 | merged |
| 7 | closed |
| 8 | the check fails (an error, as when gh fails) |
| 9 | not found |

The stub's `View` and `Merge` keep returning not found, so Merge and
finish behaves in stub mode as it does today. e2e records the PRs it
needs through the API.

### 4.10 Documentation

The pull requests design's non-goal gets a pointer to this document.
AGENTS.md "Status" lists this design and its plan once built.

## 5. Left to the builder

- Package and type names (a small watcher next to the agent manager, or
  its own package, either is fine), migration number.
- How the loop is started and stopped with the server's lifetime.
- Per-call gh timeout (something like 20 seconds).
- The JSON name of the list row's PR field (4.6).
- Exact CSS, spacing and the relative-time format, within the existing
  look.
- How tests fake GitHub (the stub `GitHub` interface is already
  injectable).
