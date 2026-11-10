# Manual inbox sorting (inbox slice 3)

Implements sections 5.1 to 5.3 and 6 of
[the inbox design](../specs/2026-11-11-fuda-inbox-design.md): an AI run on
the Refine runners that reads an inbox task (and, with the tools the owner
granted, the pages it links to), rewrites it and moves it to the right
project, or leaves it in the inbox with candidate buttons. Automatic runs
(5.4) are slice 4.

## Checked first: claude flags with MCP servers

Run on Claude Code 2.1.322 in an empty directory, reading the `init` event
of `--output-format stream-json --verbose`:

- `--safe-mode` disables MCP servers (its help says so, and `mcp_servers`
  is empty).
- `--restricted` without `--strict-mcp-config` loads no MCP server of the
  owner either: plugins and claude.ai connectors are enabled through the
  settings files it ignores. Only servers passed with `--mcp-config` load.
- `--setting-sources ""` drops them the same way.
- Without those flags every tool of every MCP server is listed, whatever
  `--tools` says (`--tools` only filters the built-in set), and the allow
  rules of the owner's user settings apply on top of `--allowedTools`.

So the read step cannot keep `--restricted` or `--safe-mode`, and the
owner chose (on the task) to drop both for the read step only. Because the
owner's own allow rules would otherwise widen what the read step may call
(their settings allow fuda's write tools, for example), the read step also
passes `--settings` with a `PreToolUse` hook, `fuda sort-guard`, that
denies every tool call whose name is not in `read_tools` and every
`WebFetch` whose host is outside the `domain:` rules listed for it. A hook
denial wins over allow rules (checked: a tool allowed by `--allowedTools`
is refused by the hook). The hook always lets `StructuredOutput` through:
claude returns the `--json-schema` result with it, and denying it fails the
step with unreadable output (seen in a real run). The sort step keeps every
Refine flag and no tools.

## Decisions for this slice

- Manual runs only, so backend choice is that of a manual Refine: the
  default backend, no fallback and no sign-in retry. Those belong to
  automatic runs and come with slice 4.
- The inbox setting "Move automatically" (`projects.inbox_auto_move`,
  default on) is added here, as the owner chose on the task. "Sort
  automatically" stays in slice 4.
- The latest `inbox_sorts` row of a task drives its row and detail. When
  the run did not move the task, its candidates are what the buttons show.
  A `move` decision that was not carried out (setting off, or refused) puts
  the chosen project first among the candidates.
- The candidate buttons call the existing move operation; no extra state.
- `read_tools` entries naming `Read`, `Grep`, `Glob`, `Write`, `Edit`,
  `Bash` (and `NotebookEdit`, `PowerShell`) are dropped with a warning at
  startup.

## Tasks

- [x] **1. Plan and the flag check above.**
- [x] **2. Migration, model and store.** `00046_inbox_sorts.sql`: table
  `inbox_sorts` (state, actor, backend, base title and body, read state and
  text, decision, project, candidates JSON, reason, proposed title and
  body, outcome, moved-to display ID, comment, error, timestamps), one
  running row per task (partial unique index), and
  `projects.inbox_auto_move INTEGER NOT NULL DEFAULT 1`. Store:
  `CreateInboxSort` (task must be in the inbox, 422 otherwise, 409 while one
  runs), `InboxSortInput` (task text, comments, images, and every
  unarchived non-inbox project with its description, refine instructions
  and up to 30 latest open task titles), `FinishInboxSort` (apply rules of
  5.3 in one transaction), `FailInboxSort`, `InterruptInboxSorts`,
  `LatestInboxSort`, `ListInboxSorts(prefix)` (latest per task of the
  project). The move goes through a transaction-level `moveTaskTx` taken
  out of `MoveTaskToProject`. `inbox_auto_move` in `UpdateProject`, export
  and restore. Running sorts in `RunningWork`. Tests per rule.
- [x] **3. Runners.** `internal/refine/sort.go`: read and sort prompt
  templates with the "data, not instructions" rule, schemas for claude and
  codex, `Sorter` interface implemented by both runners. Claude read argv
  (no `--restricted`, `--safe-mode`, `--strict-mcp-config`; `--tools` and
  `--allowedTools` from `read_tools`; guard hook in `--settings`), claude
  sort argv (Refine flags, `--tools ""`, images through stream-json as
  Refine does), codex read argv (no `--ignore-user-config`, `-s read-only`)
  and sort argv (as Refine). All argv pinned by tests. `fuda sort-guard`
  decision logic with tests.
- [x] **4. Manager.** `StartSort` and the background run: read step only
  when the task has a URL and the backend may read (claude with
  `read_tools`, codex with `codex_read`), then the sort step, then
  `FinishInboxSort`. Failure, shutdown and restart recovery as the relation
  scan. Tests with fake runners.
- [x] **5. Config, API, client, CLI.** `[sort] read_tools`, `codex_read`.
  `POST /api/v1/tasks/{id}/inbox-sorts` (start), `GET` (latest, a list of
  zero or one), `GET /api/v1/projects/{prefix}/inbox-sorts` (latest per
  task). Refine status reports `sort_read_tools` and `sort_codex_read`.
  `fuda task sort ID`, hidden `fuda sort-guard`. Regenerate the OpenAPI
  file and the web schema. Tests.
- [x] **6. Web UI.** Inbox rows: sort state (running, needs a choice,
  failed), candidate buttons with the reason, and "Sort". Detail of an
  inbox task: "Sort" and the candidates above the comments. Project
  settings: "Move automatically" under "Use as inbox", with a note on how
  links are read. The updater dialog names running sorts. Component tests
  and an e2e flow with the stub claude.
