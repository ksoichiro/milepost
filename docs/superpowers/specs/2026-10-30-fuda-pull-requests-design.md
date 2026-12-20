# fuda pull requests: finding a task from its branch or PR

Status: approved in conversation on 2026-10-30. Extends the main design
(`2026-10-24-fuda-design.md`, 4.4 domain model, 4.5 search, 4.7 MCP,
4.8 CLI, 4.9 web UI, 4.11 export), which win where this document
is silent.

## 1. Intent

An agent started from a task opens a pull request and then, sometimes,
gets archived in Paseo while the PR is still open. From the PR alone
there is often no way back to the task or to the agent that wrote it:
PR bodies carry no tracker IDs (main design 4.12), and the only record
on the task is the "Started in Paseo: agent `…`" comment, which names the
agent but not its branch or PR. A real case: one PR was found only
because it mentioned an earlier PR whose branch happened to equal its
worktree name. Its own branch did not match its worktree, so it could
not be traced directly.

This adds a record, on the task, of each pull request opened for it:
the PR URL and number, the branch, and the Paseo agent that opened it.
Search then finds the task from a branch name or a PR number or URL, and
the task detail shows which agent produced which PR.

The purpose is tracing, not PR management.

## 2. Goals, non-goals, anti-goals

### Goals

- An agent records a PR on its task with one MCP call right after
  creating the PR.
- The branch and the Paseo agent ID are filled in by the local MCP
  process, not typed by the agent, so the record reflects the session
  that really opened the PR, whatever the worktree is named.
- A task can have several PRs.
- Search finds the task from a PR URL, `#<number>`, or a branch name, and
  filter keys `pr:` and `branch:` narrow lists and searches.
- The task detail lists the PRs with their branch and agent, and the
  agent can be shown in Paseo as it can after a start.

### Non-goals

- Showing whether a PR is open, merged or closed. It would need GitHub
  calls. Wanted later if cheap, registered as a follow-up task.
  Now covered by `2026-10-31-fuda-pr-status-design.md`.
- Recording PRs automatically (a hook on `gh pr create`). The owner chose
  the explicit MCP call.
- Guessing a task from a worktree or branch name.
- Recording branches that never got a PR (later built, see
  `2026-11-06-fuda-branch-tracking-design.md`).
- Hosts other than GitHub-style `/pull/<n>` URLs.

### Anti-goals

- Anything that runs a heavy search or an AI call on every request or
  every search.
- Writing task IDs into the tracked repository (main design 4.12). The
  link lives in fuda only.

## 3. Decisions

### 3.1 Data model

New table `pull_requests`, one row per (task, PR URL):

| column      | notes |
|-------------|-------|
| id          | ULID |
| task_id     | FK to tasks, `ON DELETE CASCADE` |
| url         | normalized PR URL (3.2) |
| number      | integer parsed from the URL |
| branch      | head branch, empty when unknown |
| agent_id    | Paseo agent ID, empty when unknown |
| actor       | who recorded it |
| created_at, updated_at | as other tables |

Unique on `(task_id, url)`. Indexes on `url`, `number` and `branch` so
the search lookups in 3.4 are index hits. The same URL may be recorded
on more than one task (a PR that covers two tasks).

Recording a URL that already exists on the task updates `branch` and
`agent_id` when the new value is non-empty, and `updated_at`. It does not
create a second row.

`TaskDetail` gains `pull_requests` (oldest first). The task list rows do
not change.

Creating and removing a PR row write an activity row
(`field = "pull_request"`, `new_value` or `old_value` = the URL) and an
event (`pull_request.added` / `pull_request.removed`), following how
relations do it. The task's own `updated_at` is not changed, as with
comments and relations.
Re-recording an existing URL writes no activity and no event, so the
activity list does not repeat "linked PR #33" (builder's call, settled
during review).

### 3.2 URL validation

The URL must be `http` or `https` and its path must end in
`/pull/<digits>` (a trailing slash, query or fragment is dropped). Anything
else is `ErrInvalid` (422). The stored URL is the normalized form,
`scheme://host/owner/repo/pull/<n>`, so the same PR always compares
equal.

### 3.3 Who fills in what

The MCP tool `link_pull_request` takes `id` (task), `url`, and an
optional `branch`. The API request also carries an optional `agent_id`.

In the stdio MCP server (`fuda mcp stdio`, what the plugin runs), the
process runs in the agent's environment:

- `branch`, when not given, comes from `git rev-parse --abbrev-ref HEAD`
  in the process's working directory. A failure, `HEAD`, `main` or
  `master` leaves it empty: a PR's head is never the default branch, so
  those values mean the process is not in the PR's worktree, and
  recording them would make `branch:main` match unrelated tasks (call
  made during review).
- `agent_id` comes from `PASEO_AGENT_ID` when set. The tool does not
  expose it as an input, so an agent cannot record a wrong one.

The HTTP MCP endpoint (`/mcp`, inside the server process) must not read
its own environment or working directory, which belong to the server.
There, `branch` is whatever the agent passed and `agent_id` is empty.
`NewServer` gets an option that turns the local fill-in on, set only by
the stdio command.

The CLI does the same fill-in as the stdio server, since it also runs in
the agent's environment.

### 3.4 Search and filters

Filter language (`internal/query`):

- `pr:<value>` matches tasks with a PR whose number equals `<value>`
  (with or without a leading `#`) or whose URL equals the normalized
  `<value>`.
- `branch:<value>` matches tasks with a PR on exactly that branch.
- Both can be negated and repeated like the other keys (repeats OR,
  negation excludes).

Search (`SearchTasks`): a bare token that is a PR URL or `#<digits>` is
treated like a display ID, an exact lookup whose hits come first. A bare
token that is neither is also looked up as an exact branch name, and those
hits come next. The token is also kept as full-text input as today, so a
word that happens to equal a branch still searches text. A bare number
without `#` is not treated as a PR number, so it does not pull in every
task with a PR of that number.

Order of hits: display-ID hits, then PR URL / `#<n>` hits, then branch
hits, then full-text hits, each task once. A `#<n>` or URL token is not
also used as full-text input.

PR numbers are not scoped to a repository, so `pr:33` and `#33` match
PR 33 of every project. For one owner with a few repositories that is
acceptable, and `project:` narrows it (call made during review).

PR data is not added to the FTS index. Exact lookups on indexed columns
are enough, and branch names tokenized by `unicode61` would match on
fragments.

### 3.5 API

- `POST /api/v1/tasks/{id}/pull-requests` with
  `{url, branch?, agent_id?}`. Returns the task detail. 201 on create,
  200 on update.
- `DELETE /api/v1/tasks/{id}/pull-requests/{pr_id}`. 204.

Both are writes and carry the actor like other writes. OpenAPI and the
typed client are regenerated as usual.

### 3.6 MCP

- New tool `link_pull_request` (3.3). The description says to call it
  right after creating a pull request for the task, and that the PR URL
  is enough.
- No MCP tool for removal. A wrong link is removed from the web UI or
  the CLI.
- `get_task` and the task resource render a "Pull requests" section
  (URL, branch, agent).
- Instructions: the "Finishing work" line becomes "After creating a pull
  request for a task, call link_pull_request with its URL. Comment the
  commit SHAs on the task." The plugin's `fuda-workflow` skill gets the
  same change.

### 3.7 CLI

`fuda pr add <ID> <URL> [--branch B]` and
`fuda pr remove <ID> <PR-ID>`, shaped like the existing `fuda link add` /
`fuda link remove`. `fuda task show` lists the PRs with their IDs.

### 3.8 Web UI

The task detail gets a "Pull requests" section. Placement is next to the related tasks. Each row shows:

- `#<number>` linked to the URL (new tab), with `owner/repo` beside it.
- the branch in monospace.
- the agent ID, shortened, with the same "Show in Paseo" action the start
  dialog uses, when the agent ID is set and Paseo is enabled. The agent is
  often archived by the time this is used. If the open call fails, the
  error is shown the way the start dialog shows it, and the agent ID
  stays visible and copyable so it can be found in Paseo's history.
- a remove button, which asks for confirmation.

Agents add most PRs. The section also has an "Add" action in its header,
like Related, for a PR an agent forgot to link or one made by hand, so the
section is shown with no PRs too (the header and Add only). This replaces
the first decision of no form on the web.

How the owner uses it:

1. Open the task detail and find "Pull requests". Press Add at the right
   of its header.
2. An inline form opens under the header: the PR URL (required, focused)
   and the branch (optional, like `--branch` of `milepost pr add`). The web
   has no working directory or agent to fill these in from, so the agent
   ID stays empty.
3. Press Link or Enter. It calls `POST /api/v1/tasks/{id}/pull-requests`.
   On success the form closes and the PR appears in the list. The server
   starts the GitHub status check itself, so the status and "checked …"
   follow a moment later. A URL already on the task is updated, not
   refused.
4. A URL that is not `.../pull/<n>` is refused (422). The reason is shown
   as a toast like any failed write, and the form keeps what was typed.
5. Cancel or Escape closes the form without linking anything.

The activity list renders the new activity as "linked PR #33" and
"unlinked PR #33".

### 3.9 Export

The JSON export gains `pull_requests` and import restores them. The
Markdown export lists them under each task.

## 4. Left to the builder

- Exact wording, layout and styling of the web section, within the
  existing detail view's look.
- Names of Go types, client methods and React components.
- How the stdio fill-in is tested (an injectable env/git lookup is fine).
- Migration number and file name.
