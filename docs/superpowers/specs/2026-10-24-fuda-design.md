# fuda: a personal, agent-first issue tracker

Date: 2026-10-24
Status: approved by owner on 2026-10-24

## 1. Intent

fuda (札, "tag" / "ticket") is a lightweight issue tracker for a single
developer who does most of the actual coding through AI coding agents.
It replaces the current setup of gitignored Markdown bullet lists that are
reordered by cut and paste.

The owner spends a few minutes each morning triaging: look at the active
project's task list, pick what to do next, refine vague tasks, discard
obsolete ones, and hand ready tasks to Claude Code (started manually
through Paseo with an instruction like "do MOD-123"). During the day the
agents are the main writers: they read tasks, record progress, file
follow-up tasks, register findings from codebase analysis or user
feedback, and keep design notes. Evenings and weekends are for longer
editing sessions on task details.

The tracker is private. The projects it tracks may be public open source
(currently a Minecraft mod).

### Why not an existing tool

JIRA / Linear / GitHub Projects carry team features the owner does not
need and cannot be customized freely. Existing self-hosted OSS trackers
are heavier than a single binary on a laptop. Agent-first trackers such as
Beads, td, or Cairn store tasks in the repository, which the owner
explicitly wants to avoid: the tracker must live outside the (public)
repositories it tracks.

## 2. Goals, non-goals, anti-goals

### Goals

- One place for human triage and agent bookkeeping, usable from a MacBook
  (web), a phone over Tailscale (PWA), a terminal (CLI), and AI agents
  (MCP).
- Fast. Linear-like responsiveness: no page transitions for routine edits,
  saves happen in place, no animations.
- Agents can do everything a human can through the API: create and update
  tasks, comment, link tasks, search, list milestones.
- Data is trivially backed up and exportable.
- Safe under concurrent access from several agent sessions.
- Publishable as OSS later: English identifiers, no owner-specific
  assumptions baked in.

### Non-goals (for the initial versions)

- Multiple users, permissions, assignees. (The actor concept below is a
  label, not an account.)
- Due dates, start dates, time tracking, sprints.
- Native mobile apps.
- Full bidirectional offline sync.
- An in-app chat with agents. (Superseded by agent sessions, see
  [the agent sessions design](2026-10-31-fuda-agent-sessions-design.md).
  The project-level counterpart is
  [project chat](2026-11-02-fuda-project-chat-design.md).)

### Anti-goals

- Anything that makes the morning triage slower: multi-step forms,
  confirm dialogs for routine edits, mandatory fields beyond a title.
- Task types that behave differently from each other. The owner should
  never have to think "is this a Feature or a Task?" because the answer
  changes nothing.
- Writing tracker IDs or tracker state into the tracked (public)
  repositories.

## 3. Constraints and environment

- Runs on the owner's always-on MacBook, reached from other devices over
  Tailscale. No cloud hosting. (Agents can run on other machines
  since the [remote runner](2026-12-27-milepost-remote-runner-design.md) design,
  so the server could move to a small cloud host. That has no design yet, and
  this still describes the setup.)
- Agents (Claude Code via Paseo) run on the same machine and reach the
  server over localhost. (Superseded for projects that name a runner on
  another machine, see [remote runner](2026-12-27-milepost-remote-runner-design.md).
  Projects that name none keep this.)
- Mobile access is through a browser; connectivity is mostly available
  with short dropouts (subway).
- One human user. Possibly several agent processes at once.

## 4. Decisions made

### 4.1 Name

`fuda`. Binary, CLI command, repository, and module name. Task IDs use a
per-project prefix, for example `MOD-42`, so the product name does not
appear in IDs.

Repository: the existing `ksoichiro/todo` repository is used as is and
will be renamed to `fuda` on GitHub later; it stays private until the
owner decides to publish. Go module path is `github.com/ksoichiro/fuda`
from the first commit so the rename needs no code change.

#### Public name: `milepost` (decided 2026-12-13)

The name above is the name used until now. When the project is published, it
is named `milepost`. The identifiers that still say `fuda` (module path,
binary, plugin, launchd labels, environment variables, data directories) are
the pre-rename history, and changing them is separate work.

Why:

- A milepost is a distance marker on a road, which maps directly to what the
  tracker does with milestones, and the word is understood in English.
- `fuda` has a same-name project in the same area (TakashiAihara/fuda), the
  GitHub organization name is not available, and the word means nothing to
  English readers.

What was checked:

- GitHub and npm have only small projects with the same name.
- Trademarks in the US (USPTO) and Japan (J-PlatPat) have no same-name entry in
  the software classes (009 and 042). There is a `MILEPOST` registration in
  class 035 (consulting) in the US. If a trademark is filed later, consult a
  patent attorney first.

The public repository stays under the personal account `ksoichiro/`.

### 4.2 Architecture

A single Go binary, `fuda`, whose top-level subcommands form a small,
fixed set. Client commands are grouped under fixed nouns; process and
data management commands are grouped under their own nouns so that no
resource name ever competes with a command name:

- `fuda server run`: HTTP server. Serves the JSON API, the embedded web
  UI, and the MCP endpoint. Owns the SQLite database. This is the only
  process that opens the database file. `fuda server status` reports
  whether a server is reachable at the configured URL and its version.
- `fuda project | task | comment | link | milestone | search`: CLI
  client commands (`fuda task list`, `fuda link add`, ...). They talk
  to a running server over HTTP and never open the database directly.
  The noun set is fixed in code; adding a resource means adding a
  cobra command, never a dynamic lookup.
- `fuda mcp stdio`: MCP server over stdio for agents that want stdio
  transport. It is a thin proxy to the HTTP API of the running server.
  The server also exposes MCP over Streamable HTTP at `/mcp` so agents
  can connect without a proxy process.
- `fuda data export | import | backup`: operate through the server API
  as well, so they are safe while agents are writing.
- `fuda config`, `fuda version`: utilities.

The version is `git describe --tags --always --dirty`, embedded by
`make build` and `make install` (so also `make deploy`). A build without
it (`go build` directly) falls back to the commit hash Go records in the
binary (`vcs.revision`, plus `-dirty` when `vcs.modified`), and to `dev`
when there is none. Go records no VCS information when building in a git
worktree, so such builds show `dev` unless built with `make`.
`fuda server run` logs the version at startup.

Rationale: concentrating database access in one process removes SQLite
write-contention problems between parallel agents and makes WAL mode,
migrations, and FTS indexing straightforward.

Deployment: launchd user agent that runs `fuda server run`. The server binds to
`127.0.0.1` only by default (bind address configurable). It is never
exposed to the public internet. An optional static bearer token can be
enabled for defense in depth. It is off by default. The token is read from, in
order, the `MILEPOST_TOKEN` environment variable, the output of `token_command`
(a shell command such as a keychain lookup), a token file (`token` next to
`config.toml`, or `token_file`), and the deprecated `token` key of
`config.toml`, which still works with a warning. Keeping the secret out of
`config.toml` means an agent asked to read the config does not see it. A
configured `token_command` or `token_file` that fails is an error, not a fall
through, so the server never starts unauthenticated by mistake.

TLS and remote access: the server speaks plain HTTP. Tailscale Serve
terminates TLS in front of it (`tailscale serve --bg 127.0.0.1:<port>`),
which gives the phone an `https://<machine>.<tailnet>.ts.net` URL with a
valid certificate. This matters because service workers and PWA
installation require a secure context; `http://<tailscale-ip>:<port>`
would not qualify. Binding to localhost only also avoids the launchd
start-order problem of binding to a Tailscale IP before it exists.
Per-worktree preview servers are specified in
`2026-10-25-fuda-preview-design.md`.
Access control is the Tailscale network boundary. The repository ships
the launchd plist and the `tailscale serve` one-liner in docs.

### 4.3 Stack

Backend:

- Go (latest stable).
- SQLite through `modernc.org/sqlite` (pure Go, no cgo, FTS5 available).
  WAL mode, `busy_timeout` set, single writer serialized in the
  application with a mutex or a write queue.
- HTTP: `net/http` with the `chi` router. API handlers are defined with
  Huma v2 so an OpenAPI 3 document is generated from the Go handlers.
  The OpenAPI document drives the TypeScript client types for the web UI
  and the tool descriptions for MCP.
- MCP: the official `github.com/modelcontextprotocol/go-sdk`.
- Migrations: SQL files embedded in the binary, applied on startup
  (`pressly/goose` or equivalent).
- CLI: `cobra`. Output is human-readable by default, `--json` for
  scripts and agents.

Frontend:

- React 19 + TypeScript + Vite, built into `web/dist` and embedded in the
  Go binary with `embed`.
- TanStack Query for server state, optimistic updates and background
  refetch. TanStack Router for routing.
- Tailwind CSS for styling. No component library is required; if one is
  used it must be headless (for example Radix primitives).
- Markdown rendering with a standard library (`react-markdown` + GFM).
  Editing starts as a plain `textarea` with autosave; a code-editor
  component can replace it later.
- PWA manifest and a service worker (Workbox) for the app shell and
  read cache. Write queueing is a later step (see roadmap).

Testing:

- Go: standard `testing`, table-driven tests, `httptest` against a
  temporary SQLite file per test. The API layer is the main test surface;
  CLI and MCP are thin and tested through a few integration tests.
- Web: Vitest for units, Playwright for a small smoke suite against a
  real server with a seeded database.
- `make test` (or `task test`) runs everything; CI on GitHub Actions.

Repository layout (single repo):

```
cmd/fuda/            main
internal/server/     HTTP API, MCP endpoint, static files
internal/store/      SQLite access, migrations, FTS
internal/model/      domain types shared by store and API
internal/cli/        cobra commands (HTTP client)
internal/mcp/        MCP tool definitions (stdio proxy + HTTP handler)
web/                 Vite project
docs/                design docs, user docs
```

### 4.4 Domain model

All records have an internal ULID primary key, `created_at`, and
`updated_at` (UTC). Human-visible identity is separate where noted.

**Project**

- `prefix`: short uppercase string, unique, used in task IDs (`MOD`).
  Changeable later from project settings with a warning; existing
  numbers are kept, so `MOD-42` becomes `NEW-42`. No redirect from old
  IDs is kept. (Low blast radius because IDs are never written into
  tracked repositories, see 4.12.)
- `name`, `description`.
- Tasks could not be moved between projects in the initial version. A
  move that gives the task a new ID and keeps the old one resolving is
  designed in [the inbox design](2026-11-11-fuda-inbox-design.md),
  together with an inbox project and AI sorting.
- `next_task_number`: counter for task numbers in this project.
- `archived_at`: nullable.
- Owns its own task types, statuses, and milestones.

**Task**

- `project_id`, `number`. Display ID is `<PREFIX>-<number>`,
  for example `MOD-42`. Numbers are never reused.
- `title` (required, the only required field on create).
- `body`: Markdown, nullable.
- `type_id`: reference to one of the project's task types. Required;
  the project has a default type used when none is given.
- `status_id`: reference to one of the project's statuses. Required;
  defaults to the project's default status.
- `priority`: enum `P0`, `P1`, `P2`, `P3`, or null (no priority).
  Lower is more urgent. This is a label expressing importance.
- `rank`: a lexicographic ordering key (fractional indexing, for example
  the `fractional-indexing` scheme) used for manual ordering within a
  project. Independent of priority. Drag and drop and "move above / move
  below" operations rewrite `rank` for one task only.
- `parent_id`: nullable reference to another task, in any project
  (`2026-11-18-fuda-cross-project-tree-design.md`). Forms a tree of
  arbitrary depth. The parent's type does not restrict
  the child's type. Cycles are rejected.
- `milestone_id`: nullable.
- `completed_at`: nullable. Set automatically when the task enters a
  status whose category is `done` or `canceled`, cleared when it leaves.
- Soft delete is not used. "Discarding" a task means setting a status
  whose category is `canceled`. Hard delete exists for mistakes and is
  available through the API and CLI, not in the primary web flow.

**Task type** (per project)

- `name` (for example `Goal`, `Feature`, `Task`, `Step`), `rank` for
  display order, `is_default`.
- Purely a label used to structure and filter. No behavior depends on
  it. Changing a task's type is a single-field update and is exposed as
  a one-click action in the UI.
- Default set created with a new project: `Goal`, `Feature`, `Task`,
  `Step`, with `Task` as default. The owner can rename, add, remove.
- Invariants: exactly one default type per project. Deleting a type
  that tasks still reference is rejected unless the request names a
  replacement type (`replace_with`), in which case those tasks are
  reassigned in the same transaction. The settings UI offers the
  replacement picker inline.

**Status** (per project)

- `name`, `category`, `rank`, `is_default`.
- `category` is one of `backlog`, `todo`, `in_progress`, `waiting`,
  `done`, `canceled`. Categories are fixed by the system; names are free.
  Views that need semantics (cross-project lists, "is this finished", the
  default filter that hides finished work) use the category only.
- `waiting` is open work that cannot move until someone outside acts, such
  as an answer to a follow-up question on user feedback. It counts as
  unfinished (`open:true` keeps it). Starting an agent on a waiting task
  asks for confirmation in the web UI, and the start then moves it to
  `in_progress` like a `backlog` or `todo` task.
- Default set for a new project: Backlog (backlog), Todo (todo),
  In Progress (in_progress), Waiting (waiting), Done (done),
  Canceled (canceled). Default status is Backlog. Projects created before
  `waiting` existed get a Waiting status from a migration, ranked in front
  of their first done or canceled status, unless they already have a
  status named Waiting.
- Invariants: exactly one default status per project; at least one
  status in category `done` and one in `canceled` must exist (the
  completion logic and the "hide finished" filter depend on them).
  Deleting a status in use follows the same `replace_with` rule as task
  types.

**Milestone** (per project)

- `name`, `description`, `rank` (manual ordering; required because
  milestones without dates still have a sequence), `target_date`
  (nullable date), `completed_at` (nullable; set explicitly when the
  owner closes the milestone and used as the release record).
- Tasks reference at most one milestone.

**Comment**

- `task_id`, `body` (Markdown), `actor`.
- Append-only in spirit: editing and deleting are allowed through the
  API but the UI treats comments as a log. This is where agents record
  progress, session handoffs, discovered issues, and design notes.

**Relation**

- Link between two tasks: `task_a_id`, `task_b_id`, `kind`. `related` is
  undirected (`task_a_id` is the smaller ULID). `blocks` and `duplicates` are
  directed: for `blocks`, `task_a_id` is the prerequisite (see
  `2026-11-07-fuda-task-dependencies-design.md`), for `duplicates`,
  `task_a_id` is the duplicate and `task_b_id` the original it repeats.
  `blocked_by` and `duplicated_by` are input aliases that name the same link
  from the other task, and are never stored.
- `related` and `duplicates` may cross projects, `blocks` may not.
  `duplicates` records the fact only: the duplicate's status is not changed,
  the owner decides whether to cancel it. A pair cannot duplicate each other.
- Distinct from the parent/child tree.

**Activity**

- `task_id`, `actor`, `at`, `field`, `old_value`, `new_value`.
- Written automatically by the server for changes to status, type,
  priority, milestone, parent, title, refine (`started`, `applied`), and
  for comment creation. Body
  edits record that an edit happened, not the diff.
- Title and body edits by the same actor on the same field fold into the
  task's newest activity row while it is less than 10 minutes old, so
  autosave while typing leaves one row, not dozens. A title edited back to
  its original value removes the row.
- Read-only through the API; shown interleaved with comments in the task
  view.

**Actor**

Not a table. A free-form string carried on every write request:
header `X-Milepost-Actor` on the API, `--actor` flag or `MILEPOST_ACTOR`
environment variable on the CLI, a configuration value on the MCP
server. The web UI sends the configured owner name (default `owner`).
Agents are expected to send something like `claude-code`. Used for
display and filtering only.

The project was renamed from fuda to milepost before the public
release. The compatibility for the old names (`X-Fuda-*` headers,
`fuda.*` localStorage keys, `FUDA_*` environment variables, the
`fuda.db` file and the old directories) was removed once the owner's
install had moved, since no other install uses them. The server's own
actor names (`fuda-auto-refine`, `fuda-agent-host` and the like) are not
renamed, neither in stored history nor for new writes, so one actor keeps
one name in the activity log. They stay after the public release for the
same reason: rewriting stored history would split one actor in two for
every older entry.

### 4.5 Search

- SQLite FTS5 virtual table over task title, body, and comment bodies,
  kept in sync by the store in the same transaction. `task_fts_rows` holds
  the index rowid of each task, because FTS5 cannot look a row up by task ID
  without reading the whole index. Queries support the FTS5 syntax plus a small
  filter language in the same string: `project:MOD status:"In Progress"
  category:todo type:Feature priority:P1 milestone:"0.3" parent:MOD-12`.
- `status:` matches the status name (case-insensitive, per project).
  `category:` matches the fixed category and is the key agents and
  cross-project views should use ("everything not finished" is
  `-category:done -category:canceled`, also available as the shorthand
  `open:true`). The CLI mirrors this with `--status` and `--category`.
  MCP tool descriptions spell out the difference.
- `blocked:true` keeps the tasks that have a `blocks` prerequisite that is
  not done or canceled, `blocked:false` the others.
- `label:` matches a label name (case-insensitive, per project). See
  `2026-11-03-fuda-labels-design.md`.
- Searching by display ID (`MOD-42`) returns that task first.
- A bare number (`42`) also matches the tasks whose number starts with it
  (`MOD-42`, `MOD-420`), in every project unless `project:` narrows it. They
  come right after the exact display ID and pull request matches. The
  free-text part also matches substrings of the title, body and comments (a
  fragment of a Japanese sentence, a word middle), after the full-text
  matches and without a snippet. The same text rule applies to the list
  filter.
- Pull requests recorded on tasks add the `pr:` and `branch:` filters and
  exact PR and branch lookups in search. See
  `2026-10-30-fuda-pull-requests-design.md`.
- A `related` endpoint returns the parent, children, and relations of a
  task in one call so agents can walk the neighborhood cheaply.
- Semantic search is out of scope initially. The schema reserves nothing
  for it; an embeddings table can be added later.

### 4.6 API

JSON over HTTP under `/api/v1`. Resources: projects, task-types,
statuses, milestones, tasks, comments, relations, activity, search.
Conventions:

- Tasks are addressed by display ID (`/api/v1/tasks/MOD-42`) in all
  public interfaces. Internal ULIDs are returned but never required.
- `PATCH` with a partial body for updates. Every field independently
  updatable. Ordering operations are `POST /tasks/{id}/move` with
  `{ "after": "MOD-7" }` or `{ "before": "MOD-9" }` or
  `{ "position": "top" | "bottom" }`.
- List endpoints accept the same filter language as search plus
  `sort=rank|priority|updated|created` and cursor pagination. Default
  list for a project hides `done` and `canceled` categories unless asked.
- Writes return the full updated resource. Concurrency control through
  `updated_at` compare-and-set is optional (`If-Unmodified-Since`-style
  header); last write wins when absent. Comments never conflict because
  they are appends.
- Errors are RFC 9457 problem details (Huma default).
- OpenAPI document served at `/api/openapi.json`.

### 4.7 MCP

Tools, each mapping to one API call and documented with the owner's
vocabulary so agents use them correctly:

- `list_projects`
- `list_tasks` (filters as above)
- `search_tasks` (free text + filters)
- `get_task` (returns task, comments, activity, parent, children,
  relations in one payload)
- `create_task`, `update_task`, `move_task`, `delete_task`
- `add_comment`
- `link_tasks`, `unlink_tasks`
- `link_pull_request` (see `2026-10-30-fuda-pull-requests-design.md`)
- `list_milestones`, `create_milestone`, `update_milestone`
- `list_labels` (see `2026-12-10-fuda-label-tools-design.md`)
- `list_statuses`, `list_task_types` (so agents can resolve names)

Resources: `fuda://tasks/MOD-42` returning the same payload as
`get_task` as Markdown, for agents that prefer resources.

The MCP endpoint takes the actor name from its configuration so every
write by an agent is attributed.

### 4.8 CLI

Mirrors the API for humans and shell scripts. Examples:

```
fuda task list -p MOD --status todo
fuda task show MOD-42
fuda task create -p MOD "Fix lighting in nether portal" --type Task --priority P1
fuda task update MOD-42 --status "In Progress"
fuda task move MOD-42 --after MOD-7
fuda comment add MOD-42 -m "Implemented in commit abc123"
fuda link add MOD-121 MOD-123
fuda search "portal lighting" -p MOD
fuda data export --format markdown --out ./backup/
```

`--json` on every command. Server address from `MILEPOST_URL` or config
file, default `http://127.0.0.1:<port>`.

### 4.9 Web UI

> Refined by [the web UI design](2026-10-24-fuda-web-design.md)
> (2026-10-24), which wins where the two differ. The main change: the
> task list is grouped by priority by default, not by status, because
> the morning triage scans by urgency. Status grouping remains available
> with equal capability.

Three screens in the initial version, all responsive (single column on
phones, list + detail on wide screens):

1. **Project task list.** The morning screen. Grouped by status
   (default) or by milestone, ordered by `rank` within a group. The list
   is flat: one row per task regardless of hierarchy. A row whose task
   has a parent shows the parent's ID as a small label; children are
   listed in the detail panel, not nested in the list. `rank` is a
   single project-wide ordering, and `position: top | bottom` on the
   move endpoint means the top or bottom of the whole project ordering
   (which is also the top or bottom of whatever group the task is shown
   in). Inline editing of title, status, type, priority, milestone
   directly in the row. Keyboard driven: `c` creates a task at the top
   of the current group with the title field focused; `Enter` opens;
   `Esc` closes. Filtering by the same filter language as the API.
   Finished tasks hidden by default with a toggle.
2. **Task detail.** Opens as a side panel on wide screens and as a page
   on phones. Title and body are edited in place with debounced autosave
   (no save button; a subtle "saved" indicator). Below the body: parent
   and children, related tasks, then the comment and activity log with a
   comment box at the bottom. Type, status, priority, milestone, parent
   are single-click selectors.
3. **Milestones.** Ordered list with drag handle or move up / down
   buttons, target date, counts of open and finished tasks, "complete
   milestone" action that sets `completed_at`.

Plus a project switcher, a project settings page for statuses and types,
and a global search box.

Drag and drop reordering of tasks is designed for (rank model, move
endpoint) but the first version may ship with "move up / move down /
move to top" buttons and keyboard shortcuts; the owner accepted this
as a later refinement.

Slice 3 added drag and drop, specified in [the polish design](2026-10-25-fuda-polish-design.md).

### 4.10 Offline

PWA installable from the phone, app shell cached, last fetched lists and task
details served from cache when offline, with a visible offline indicator.

Task writes made while offline (edits, moves, task creation, comments) are
kept in an IndexedDB queue and replayed in order when connectivity returns,
using `expected_updated_at` to detect conflicts and surface them rather than
silently overwrite. Other writes fail fast with a clear message. Specified in
[the offline write queue design](2026-11-08-fuda-offline-write-queue-design.md).

### 4.11 Export, import, backup

- `fuda data export --format json` writes one JSON file containing all
  projects, settings, tasks, comments, relations, milestones, activity.
  `fuda data import` restores it into an empty database. This is the
  migration path if the schema or the tool changes. Both work in pieces, see
  [Export and import in pieces](2027-01-01-milepost-streaming-snapshot-design.md).
- `fuda data export --format markdown` writes a directory tree:
  `MOD/MOD-42.md` with YAML front matter (type, status, priority,
  milestone, parent, relations, timestamps) and the body followed by
  comments. Read-only, for grep, for pasting into an agent prompt, or
  for publishing a subset.
- `fuda data backup` asks the server to run `VACUUM INTO` a timestamped
  copy next to the database. A launchd timer can call it nightly.

### 4.12 Tracked repositories stay clean

Tracker IDs are not written into anything that reaches the tracked
repository's remote: commit messages (merge commits included), branch
names, PR titles and bodies, or files. A public reader who finds
`MOD-42` in the history will go looking for an issue tracker they cannot
reach, which is a poor experience for an open source project. Instead
the link goes the other way:

- When an agent finishes work on a task it adds a comment with the
  commit SHA(s), branch, or PR URL. The agent instructions (CLAUDE.md of
  the tracked repository, or the MCP tool descriptions) ask for this.
- A task may carry structured `links` in its body or a dedicated
  `external_url` list in a later version; for the initial version a
  comment is enough.
- Items worth public discussion get a GitHub issue created by the owner
  and its URL recorded on the task.

A task ID in a local-only branch name is not enough to keep it out of
the remote: renaming the branch before pushing still leaves the old name
in the message of any merge commit made on it (`Merge branch 'main' into
implement-mod-42`), and that message reaches `main`. Agents therefore
never put the ID in branch names at all. Sessions started from fuda
keep Paseo's generated worktree and branch names for the same reason
(see the Paseo launch design). fuda's own agent sessions keep generated
branch names but name the worktree directory after the task: no git
operation carries a directory name to the remote, and an agent that
copies the path into a commit or PR is caught by the guard below (agent
sessions design 4.5).

Instructions alone do not stop a slip, so the Claude Code and Codex plugins also
check mechanically. A `PreToolUse` hook on the Bash tool runs
`fuda agent guard`. It looks only at `git push` and `gh pr create` or
`gh pr edit`, and only in a repository that is the `repo_path` of a
project. For `git push` it scans the current branch name, the ref
arguments, and the messages and added lines of the commits that no
remote-tracking ref has yet. For `gh pr create/edit` it scans the
command text and any `--body-file`. It matches IDs of that project's own
prefix only (case-insensitive, standing alone), so `UTF-8`, `SHA-256`
and CVE numbers never trigger it. On a hit it denies the tool call and
lists where the IDs are. It fails open when the server, the project or
git cannot be read. Git hooks are not used on purpose: the rule binds
fuda's agents, not the owner's own pushes. The escape hatch is
`MILEPOST_ALLOW_TASK_IDS=1`, in the hook's environment or in front of the
command, and agents use it only when the owner says so. Codex requires hook
review and trust before non-managed hooks run. fuda also passes the guard as a
session hook to Codex task sessions, subject to the same trust requirement.

### 4.13 Events for future automation

The server keeps an append-only `events` table (task created, status
changed, comment added, and so on) and can POST each event as JSON to
configured webhook URLs. Nothing consumes it in the initial version. It
is the hook for a later Paseo integration or an in-app agent launcher.
Delivery is deferred to slice 4, and the table is written today.

## 5. Roadmap (suggested slices)

1. **Core**: schema, store, API for projects / types / statuses / tasks /
   comments / relations / milestones, FTS search, CLI, MCP, JSON
   export/import. Usable from Claude Code before any UI exists.
2. **Web**: project list screen, task detail panel, milestones screen,
   settings, search. Keyboard shortcuts. PWA shell with read cache.
3. **Polish**: drag and drop, Markdown export. The backup command and
   launchd templates shipped in slice 1, and webhook delivery moved to
   slice 4.
4. **Later**: webhook delivery, semantic search,
   agent launching (the
   Paseo launch, since removed),
   additional relation kinds. Agent launching shipped on 2026-10-25. The
   others were reviewed on 2026-10-26 and none was needed yet, so they
   are tracked as individual backlog tasks in fuda rather than planned
   as a slice. Agent sessions inside fuda (start an agent on a task,
   talk to it, answer its approvals, merge and finish) shipped on
   2026-10-31, see
   [the agent sessions design](2026-10-31-fuda-agent-sessions-design.md).
   The offline write queue shipped on 2026-11-08, see
   [the offline write queue design](2026-11-08-fuda-offline-write-queue-design.md).

## 6. Left to the builder

- Exact port, config file format and location (XDG-style under
  `~/.config/fuda` and `~/.local/share/fuda` suggested).
- Fractional indexing implementation details and rebalancing strategy.
- Pagination cursor format.
- Whether Huma is kept or replaced by hand-written handlers plus a
  hand-maintained OpenAPI file, as long as an OpenAPI document exists and
  drives the TypeScript types.
- Keyboard shortcut map beyond the ones named.
- Visual design. Plain, dense, readable; dark mode following the system.
- Test fixture and seed data layout.
