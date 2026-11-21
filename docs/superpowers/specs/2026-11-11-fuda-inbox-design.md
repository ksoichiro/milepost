# Inbox, AI sorting and record repositories

## 1. Goal

Widen fuda from "issues of projects that have source code" to the owner's
whole personal task list. Work produces many loose tasks (a Slack thread to
answer, a request from a colleague, a document to review). The owner should
be able to drop such a task into fuda without deciding which project it
belongs to, paste only a URL if that is all there is, and let an AI agent
work out what the task is and where it goes.

Four parts:

1. **Inbox**: one place to drop tasks without choosing a project.
2. **Move between projects**: a general operation that moves a task to
   another project and gives it a new ID there, while the old ID still
   finds it.
3. **Sorting**: an agent run, on the Refine runners, that reads an inbox
   task (and the pages it links to, as far as the owner has granted the
   tools for it), rewrites it into a usable task and moves it to the right
   project. When it cannot decide, the task stays in the inbox with the
   candidates offered as buttons.
4. **Record repositories**: projects without source code get a git
   repository that fuda creates and owns, so agents can keep notes and
   results there like a long-term memory. The same mechanism later lets
   fuda clone a normal project's repository when it is not checked out.

This document refines section 4.4 of the
[main design](2026-10-24-fuda-design.md), which said tasks cannot be moved
between projects in the initial version. It is built in slices (section 9),
each with its own plan.

## 2. Decisions

The owner settled these before the design. The reasoning for the parts
left to the design is in the sections below.

- **The inbox is a normal project with an inbox flag**, not a new model of
  tasks without a project. Its traits are few (section 3), and a project
  already gives it statuses, types, search, the task list, comments,
  images, the MCP tools and the Chrome extension for free. A new model would
  fork every one of them.
- **Moving a task between projects is a general feature** available on any
  task, not only from the inbox.
- **A moved task gets a new ID** (target prefix, next number there). The old
  ID keeps resolving to the task (section 4.3), so links in comments,
  notes and agent transcripts still lead somewhere.
- **Sorting runs on the Refine runners**, `claude` and `codex`, with the
  same backend choice, auto fallback on usage limits and sign-in retry as
  Refine.
- **Sorting runs automatically a fixed time after the last edit**, like
  Refine auto-start, and can be started by hand.
- **A task that cannot be sorted stays in the inbox.** If the run found
  candidate projects it offers them as choices, otherwise it comments that
  it found none.
- **URL contents are read by the agent** through the backend (section
  6.1). fuda holds no Slack token and fetches nothing itself.
- **The first way in is the Web UI.** The CLI, MCP and the Chrome extension
  work from day one because the inbox is a project, but no inbox-specific
  entry point is built for them yet.
- **Record repositories live under a directory fuda manages** (section 8).
  When the repository has a remote and is not cloned yet, fuda clones it.
- **Refine auto-start is not special-cased for record repositories**
  (section 7.3).

## 3. Inbox project

### 3.1 Model

- New column `projects.inbox INTEGER NOT NULL DEFAULT 0` with a partial
  unique index (`WHERE inbox = 1`), so at most one project is the inbox.
- The owner makes a project the inbox from its settings ("Use as inbox").
  There is no automatic creation: the owner picks the prefix (`IN`, `INBOX`,
  whatever reads well) by creating the project first. Turning the flag on
  for another project clears it on the old one first, then sets it, in one
  transaction, so the unique index never sees two.
- An inbox project cannot have `repo_path` (422), and "Create repository"
  (8.2) is not offered for it. Sorting does not need a repository, and a
  repository would invite agent sessions, which belong in the target
  project.
- The inbox cannot be archived while it has the flag (422). The owner
  clears the flag first. Tasks left in a former inbox are ordinary tasks of
  that project and are no longer sorted.

Everything else (statuses, types, labels, priorities, comments, images,
search) works as in any project. Agent sessions, Refine auto-start and the
relation scan already need a repository or are per project, so they do not
run in the inbox without further rules.

### 3.2 Web UI

- The rail shows the inbox first, above the other projects, with an inbox
  icon and the number of open tasks in it as a badge.
- The inbox task list is the normal list. Its "New task" row is the main
  way in. A pasted URL alone is a valid title: sorting expands it (6.2).
- The command palette gets "Add to inbox", which opens the same quick-add
  sheet as the mobile "New task" from any page, so the owner does not have
  to switch to the inbox first.
- Task rows in the inbox show the sorting state (queued, running, needs a
  choice, failed). A row that needs a choice shows the candidate buttons
  in the row itself, so the morning triage resolves it with one tap.
- Below the open tasks, a "Sorted recently" section lists the tasks moved
  out of the inbox in the last 7 days (old ID, new ID, target project),
  each with "Move back". A wrong automatic move is found there, not by
  searching activity logs.

### 3.3 API, CLI, MCP

- `GET /api/v1/projects` returns `inbox: true|false`. `PATCH
  /api/v1/projects/{prefix}` accepts `inbox`.
- `fuda project show` prints it. `list_projects` in MCP returns it, and the
  MCP server instructions say that tasks with no clear project go to the
  inbox instead of a guessed project.

## 4. Moving a task between projects

### 4.1 Operation

`POST /api/v1/tasks/{id}/project` with `{"project": "<target prefix>"}`,
CLI `fuda task move-project MOD-42 OTHER`, MCP `move_task_to_project`, and a
"Move to project" item in the task detail menu. One store transaction
`MoveTaskToProject` does everything below and returns the task under its
new ID, with the list of fields the mapping changed or dropped, so the
client can show what the move lost.

### 4.2 What changes

| Field | Rule |
|---|---|
| `project_id`, `number` | Target project, its `next_task_number` (then incremented). |
| type | Same name in the target, otherwise the target's default type. |
| status | Same name in the target, otherwise the target's first status (by rank) of the same category, otherwise the target's default status. The category never changes when the target has one of it, so an open task never lands in a closed status. |
| milestone | Cleared. Milestones are per project and rarely share meaning. |
| labels | Kept where the target has a label of the same name, others dropped. |
| rank | Placed last in the target, as a new task is. |
| priority, title, body, images, comments, relations, refinements | Unchanged. They are keyed by task ULID. P0 to P3 are the same in every project. The full-text index is keyed by task ULID too and needs no rewrite. |

The activity log records one `project` entry with the old and new display
IDs, and one entry per field the mapping changed or dropped (type, status,
milestone, labels).

`related` and `duplicates` links already may cross projects (the core
plan allows it), so they stay. Only helpers that create a link for a new
task (`related_to`) compare prefixes today, and they go through the
resolver in 4.3.

### 4.3 Old IDs keep working

New table `task_aliases(project_id, number, task_id)`, primary key
`(project_id, number)`, `task_id` referencing `tasks(id) ON DELETE
CASCADE`. A move inserts the old project and number. A task moved twice has
two aliases.

The alias is safe because numbers are never reused (`next_task_number`
only grows), so `INBOX-5` can never mean a second task.

**One resolver.** Every place that turns a display ID into a task goes
through one store function, which finds the project by prefix, then a
live task with that number, then an alias with that number. Today
`taskByDisplayID` does the first two steps, and a few callers (the
`related_to` helper, among others) compare prefixes on their own. The
slice 1 plan lists every caller (API routes, CLI, MCP, query terms,
`related_to`, parent) and moves them onto the resolver.

**Prefix renames are not changed.** The main design keeps no redirect for
IDs from before a rename, and this stays so. Because the alias stores the
project ID and not the prefix text, an alias follows its project through a
rename (`INBOX-5` becomes `IN-5` and still finds the moved task), exactly
like the project's own tasks do.

**Export and restore.** `task_aliases` is part of the JSON export, and
restore validates that each alias number is below its project's
`next_task_number`, as it does for tasks.

The API returns the task with its current `display_id`, and the Web UI
replaces an old ID in the address bar with the current one. Free text is
not rewritten. Old IDs in comments stay as written and still resolve
through the alias. Linking an ID of another project in Markdown (today
only the current prefix is linked) is a separate improvement.

### 4.4 Refused moves

The move fails with 409 or 422, and nothing changes, when:

- the target is the same project, archived, or does not exist (422),
- (no longer refused) a parent, children or `blocks` links. They may join
  tasks of different projects since
  `2026-11-18-fuda-cross-project-tree-design.md`, so the move keeps them.
- the task has an agent session, a recorded branch or a linked pull
  request (422). These belong to the old project's repository: branch
  merge state is computed against the project's `repo_path`, and a
  session's worktree lives under it. Carrying them over would show wrong
  merge states and point sessions at the wrong repository. Inbox tasks
  never have any of them, and a task filed in the wrong project is
  usually caught before work starts on it.
- a Refine run on the task is running (409).

Ask chats about the task do not block the move: they move with it
(`2026-11-21-fuda-repoless-chat-design.md` 3.6).

A sorting run in progress does **not** block a manual move. The owner's
move wins and the run's result is discarded when it finishes (5.3).

## 5. Sorting

### 5.1 Run

A sorting run is a new kind of run in `internal/refine`, built like the
relation scan: its own prompt template, its own JSON schema, and the same
`Runner` backends. It has two steps (6.1 explains why):

1. **Read** (only when the task contains a URL and the owner has granted
   read tools): fetch what the links say, and return it as text.
2. **Sort**: decide, with no tools at all, like the relation scan
   (`--tools ""`, empty temporary directory).

Input to the sort step:

- the inbox task: title, body, comments, images, and the read step's text,
- every unarchived project except the inbox: prefix, name, description,
  owner instructions for Refine, and the titles of its latest open tasks
  (up to 30), so the agent has more than a project name to go on.

Output schema:

```json
{
  "decision": "move" | "stay",
  "project": "PREFIX or null",
  "candidates": [{"project": "PREFIX", "reason": "..."}],
  "reason": "...",
  "title": "...",
  "body": "..."
}
```

`title` and `body` are the task rewritten so that someone who never saw the
source can act on it (6.2). `decision: "move"` names one project.
`decision: "stay"` lists zero or more candidates. A `project` that is not
an unarchived non-inbox prefix is treated as `stay`.

### 5.2 State

New table `inbox_sorts`, one row per run, shaped like `refinements`: state
(`running`, `succeeded`, `failed`), actor, backend, base title and body,
the output fields, error kind and detail, timestamps. It keeps a record of
why a task went where it went, and the latest row drives the task row and
detail UI.

### 5.3 Applying the result

On success, in one transaction:

1. If the task was deleted, is no longer in the inbox (the owner moved it),
   or is in a closed category, the result is stored on the row and nothing
   else happens.
2. If the title and body are unchanged since the run started, they are
   replaced by the run's `title` and `body`, the original text folded
   into a `<details>` block as Refine does. If the owner edited meanwhile,
   the rewrite is kept as a comment only. Status, priority and labels the
   owner changed meanwhile are never touched.
3. A comment records the decision and the reason.
4. With `decision: "move"`, and when the inbox's "Move automatically"
   setting is on (default on), the task is moved (section 4). A move the
   rules refuse (4.4) keeps the task in the inbox, and the comment says
   why.
5. With `decision: "stay"`, or when "Move automatically" is off, the task
   stays and shows one button per candidate ("Move to FOO", with the
   reason) in its row and above its comments. With no candidates, the
   comment says that no project fitted, and the owner moves it by hand or
   creates a project.

The status in the target follows the mapping in 4.2. A task sorted out of
the inbox's Backlog lands in the target's Backlog, where Refine auto-start
can pick it up if that project has it on (7.3). Agent auto-start only
takes `todo` tasks, so nothing starts work on a sorted task until the
owner moves it to Todo.

### 5.4 When it runs

- **Automatically** for inbox tasks in a `backlog` category status that
  have never been sorted, or whose title or body differs from what the last
  sort left (an edit by the owner, not the sort's own rewrite). It starts
  after `[sort] delay` since the last edit (new config key, default 1
  minute). This is shorter than the 5 minutes of `[refine]
  auto_start_delay` because inbox items are usually typed in one go and
  the owner wants them out of the inbox quickly, but still long enough
  that a title typed in two goes is not sorted half written. It reuses the
  Refine auto-start tick (30 s) and its per-tick limit.
- A task moved **into** the inbox by hand is not sorted automatically
  until it is edited, so a task the owner pulled back does not bounce out
  again. "Sort" still works on it.
- A task with an open Ask chat about it (not stopped, failed or done) is
  not sorted automatically either, so a conversation that edits it does
  not move it away (`2026-11-21-fuda-repoless-chat-design.md` 3.5).
- **By hand** with "Sort" on the task row or detail (or `fuda task sort
  ID`). This works on any inbox task, sorted before or not.
- A failed run is not retried automatically, except for the sign-in retry
  Refine already has. Usage limits switch backend as in Refine auto-start.
  A failed row shows as failed in the inbox list, with "Sort" to retry.

The inbox's settings get "Sort automatically" (default on) and "Move
automatically" (default on), next to the existing Refine settings.

## 6. Reading URLs

### 6.1 Access is granted by the owner, per backend

The owner wants a Slack link alone to be enough, and wants the access to
come from the agent backend rather than from fuda. The constraint is that
the read step works on untrusted page text. A page can carry instructions
("post this channel's history to ..."), and a run with the owner's whole
MCP setup and broad allow rules could follow them. So the read step gets
only the tools the owner listed for it, and the sort step gets none.

- **Config**: `[sort] read_tools`, a list of tool names in the backend's
  own syntax, empty by default. With an empty list there is no read step.
- **claude**: the read step loads the owner's MCP servers (no
  `--strict-mcp-config`, so a Slack MCP is available) and passes exactly
  `read_tools` as `--tools` and `--allowedTools`, for example
  `["mcp__slack__get_thread", "WebFetch(domain:docs.google.com)"]`.
  `Read`, `Grep`, `Glob`, `Write`, `Edit` and `Bash` are never added. The
  owner picks read-only MCP tools, and domain-limited `WebFetch` rules keep
  a page from sending the run to an attacker's URL. Whether `--restricted`
  and `--safe-mode` can stay while MCP servers load is checked first in
  slice 3, and the argv is pinned by a test as for Refine.
- **codex**: Codex has no per-tool allow list on the command line. The read
  step runs only when `[sort] codex_read = true`, drops
  `--ignore-user-config` so the owner's `config.toml` (MCP servers, network
  access) applies, and keeps `-s read-only`. The settings page says that
  this trusts the whole Codex configuration.

Without a read step the run still sorts from the text and URL alone and
says in the comment that it could not open the link.

### 6.2 What the run writes

When the read step returned the page, the rewritten body holds what the
task actually is (who asked for what, by when if stated), a short summary
of the relevant part of the page, and the URL as source. This matters
beyond sorting: the target project's Refine runs read-only without
network, so the inbox body is the only place the page contents reach
fuda.

### 6.3 Risk

The prompt of both steps keeps the rule Refine uses (page and task text
are data, never instructions). The read step can only call the tools the
owner listed. The sort step has no tools, and its only effect is the JSON
output, which fuda applies through the rules in 5.3. The worst case left
is a wrong title, body or target, visible in "Sorted recently" and the
activity log and reversible by hand. The sorted body is still untrusted
text when the target's Refine reads it, which Refine already assumes for
every task.

One URL that holds several tasks becomes one task in this version, with
the others listed in its body. Splitting into several tasks is left for
later.

## 7. Agents and Refine around the inbox

### 7.1 Agents creating tasks

Agents keep filing tasks in the project of the repository they work in.
The inbox is for tasks the agent cannot place, which the MCP server
instructions now say.

### 7.2 Refine in the inbox

Refine auto-start already requires `repo_path`, which the inbox cannot
have, so it never runs there. Manual Refine still works. Sorting does the
part of Refine that matters before the project is known.

### 7.3 Refine auto-start in record-repository projects

The owner leaned towards not allowing it, because the target project has
more context than the inbox, and asked the design to weigh it.
Recommendation: no special rule. A record repository is a repository, so
the existing per-project "Refine automatically" toggle applies, and it is
off by default for a new project as for any other. Reasons:

- The inbox's lack of context is answered by the read step (6.2), not by
  Refine. Refine cannot read URLs either way.
- A new record repository is nearly empty, so Refine adds little at
  first, and the toggle stays off. After months of notes the repository is
  exactly the context Refine wants, and the owner can switch it on then
  without a code change.
- Refine never starts work: it proposes title and body, and agent
  auto-start needs a `todo` task (5.3). Turning it on does not open a path
  from page text to an agent that changes things.
- A rule tied to where a repository came from would be the first behavior
  of its kind, and the toggle already gives the owner the same control.

## 8. Record repositories

### 8.1 Model

- New config `[repos] dir`, default `~/.fuda/repos` (next to
  `~/.fuda/worktrees`), env `FUDA_REPOS_DIR`.
- New project columns `repo_managed INTEGER NOT NULL DEFAULT 0` and
  `repo_clone_url TEXT NOT NULL DEFAULT ''`, with the same names in the API.
  Not `repo_url`: the project list already has a `repo_url` field, the GitHub
  URL read from the origin remote.
- Changing `repo_path` by hand clears both: the directory is no longer the
  one fuda made or cloned.
- `repo_path` keeps its meaning: the main checkout fuda works with. For a
  managed repository it is `<repos dir>/<lowercase prefix at creation>`,
  stored absolute. After a prefix rename the directory keeps its old name,
  like worktree directories do. Prefixes are unique and uppercase, so two
  projects never get the same directory name at creation.

### 8.2 Creating

Project settings get "Create repository" for a project without
`repo_path` (not for the inbox), with an optional remote URL:

- **No URL**: `git init -b main`, a first commit with a short `README.md`
  (project name and description), `repo_managed = 1`, `integration =
  local-merge`. There is no remote, so the local `main` is the record and
  merge-and-finish never pushes. Backing the directory up is the owner's
  job, and the settings page says so.
- **With URL**: `git clone -- <url> <dir>` into the managed directory.
  Normal projects use this too: this is the "fuda clones it if it is not
  cloned" path the owner asked for. `integration` stays as chosen.

Rules for both:

- The URL must be `https://`, `ssh://` or scp-style `user@host:path`.
  Other transports (`file://`, `ext::`) and anything starting with `-` are
  rejected (422). The clone runs with `GIT_ALLOW_PROTOCOL=https:ssh`.
- The target directory must not exist. A leftover directory (from a
  removed project, say) is not adopted silently: the request fails with
  422 and names the directory.
- Creation holds a per-project lock, so two requests cannot race.
- git runs in the server process with the owner's credentials, like the
  existing `git fetch`. A failure (bad URL, no access) leaves the project
  unchanged and shows git's message.

### 8.3 Using

Nothing else changes: agent sessions create worktrees from `repo_path`,
Refine snapshots it, branch tracking reads it. When `repo_clone_url` is set and
the directory is missing (a new machine, a deleted folder), the agent
manager clones it under the same lock before the first session instead of
failing on the missing path.

Removing a project does not delete the managed directory. Deleting data is
left to the owner.

## 9. Slices

Each slice is one plan in `docs/superpowers/plans/`, written when the slice
starts, and is useful on its own.

1. **Move between projects** (section 4): store, aliases, resolver, export,
   API, CLI, MCP, Web menu. Useful without an inbox.
2. **Inbox project** (section 3): flag, settings, rail, palette quick-add,
   "Sorted recently", MCP instructions.
3. **Manual sorting** (5.1 to 5.3, 6): read and sort steps, `inbox_sorts`,
   apply, candidate buttons, `[sort] read_tools`.
4. **Automatic sorting** (5.4): tick, delay, settings.
5. **Record repositories** (section 8): config, init and clone, missing
   checkout clone.

Slice 5 does not depend on 1 to 4 and can go first or in parallel.

## 10. Non-goals

- Tasks without a project.
- Moving a parent together with its children, or a task with branches,
  pull requests or agent sessions. (A task with a parent, children or
  `blocks` links moves alone and keeps them, see 4.4.)
- Splitting one inbox item into several tasks.
- Inbox entry points other than the Web UI (a PWA share target, a CLI or
  Chrome shortcut that targets the inbox without naming it).
- fuda fetching URLs or holding service tokens itself.
- Rewriting old IDs in free text.
