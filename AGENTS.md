# AGENTS.md

Orientation for AI coding agents (Claude Code, Codex, others) working on
fuda. Keep this file short; details live in the linked documents.

## What fuda is

fuda is a personal, agent-first issue tracker: one Go binary that owns a
SQLite database and serves a JSON API, an embedded web UI, a CLI client,
and an MCP server. One human triages tasks in the morning; AI agents are
the main writers during the day. It runs on the owner's always-on
MacBook behind Tailscale. It is private for now and may be published as
open source later, so identifiers, comments, and docs are in English.

## Read first

1. `docs/superpowers/specs/2026-10-24-fuda-design.md`: the design. What is
   being built and the decisions already made (sections 4.x). If the
   spec and the code disagree, the spec is right. If the spec should
   change, change the spec before the code.
2. `docs/superpowers/specs/2026-10-24-fuda-web-design.md`: the web UI
   design (slice 2). It refines sections 4.9 and 4.10 of the main design
   and wins where they differ.
3. `docs/superpowers/plans/2026-10-24-fuda-web.md`: the implementation
   plan for slice 2 (web UI). Tasks are checkboxes; work them in order,
   one commit per task. Slice 3 was built from
   `docs/superpowers/plans/2026-10-25-fuda-polish.md` and slice 1 from
   `docs/superpowers/plans/2026-10-24-fuda-core.md`, both kept for history.

## Status (2026-10-26)

Slice 1 (API, CLI, MCP, export), slice 2 (web UI) and slice 3 (drag and
drop, Markdown export) are merged into `main`. Of the "later" items in spec
section 5, agent launching is done (see below); the rest (offline write
queue, webhook delivery, semantic search, additional relation kinds) are
not needed yet and live as backlog tasks in fuda itself, not in a plan
here. There is no next slice; new work starts from a fuda task.
Refine (an AI rewrite of a task's title and body through `claude -p`) and
the per-worktree previews are merged too. Refine's spec is
`docs/superpowers/specs/2026-10-25-fuda-refine-design.md` and its plan is
`docs/superpowers/plans/2026-10-25-fuda-refine.md`.
"Start in Paseo" (starting a Paseo agent on a task in a new worktree of the
project's repository) is merged into `main`. Its spec is
`docs/superpowers/specs/2026-10-25-fuda-paseo-launch-design.md` and its plan
is `docs/superpowers/plans/2026-10-25-fuda-paseo-launch.md`.
Choosing the Claude model refine runs on (config, environment, or the
Preferences "Server" section) is built from
`docs/superpowers/specs/2026-10-27-fuda-refine-model-design.md` and
`docs/superpowers/plans/2026-10-27-fuda-refine-model.md`.
Drag and drop on touch screens (a grip on task rows, the existing grips of
the other lists) is merged too. Its spec is
`docs/superpowers/specs/2026-10-27-fuda-touch-reorder-design.md` and its
plan is `docs/superpowers/plans/2026-10-27-fuda-touch-reorder.md`.
Open questions (the refine blanks left in a task body, listed above the
description and answered from there) are merged too. Its spec is
`docs/superpowers/specs/2026-10-29-fuda-open-questions-design.md` and its
plan is `docs/superpowers/plans/2026-10-29-fuda-open-questions.md`.
The Claude Code plugin (`plugins/fuda`, marketplace in `.claude-plugin/`, MCP
usage instructions, `fuda agent context`) is built from
`docs/superpowers/specs/2026-10-29-fuda-agent-plugin-design.md` and
`docs/superpowers/plans/2026-10-29-fuda-agent-plugin.md`.
Loading the fuda plugin into every agent task session from a copy embedded in
the binary, whatever the owner installed, is built from
`docs/superpowers/specs/2026-11-03-fuda-agent-plugin-injection-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-agent-plugin-injection.md`.
The marker on task rows with a refine proposal waiting, and Dismiss next to
Apply, are built from
`docs/superpowers/specs/2026-10-30-fuda-refine-pending-design.md` and
`docs/superpowers/plans/2026-10-30-fuda-refine-pending.md`.
Refine objections (a warning on the proposal when the task no longer fits
the repository: already resolved, target gone, or conflicting) are built
from `docs/superpowers/specs/2026-10-30-fuda-refine-objection-design.md` and
`docs/superpowers/plans/2026-10-30-fuda-refine-objection.md`.
Agent sessions (starting a Claude Code agent on a task from fuda, an Agent tab
with the conversation, approvals and questions, and Merge and finish) are
built from `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md`
and `docs/superpowers/plans/2026-10-31-fuda-agent-sessions.md`.
Pull requests recorded on a task (`link_pull_request`, `fuda pr add`, the
`pr:` and `branch:` filters, the task detail's "Pull requests" section) are
built from `docs/superpowers/specs/2026-10-30-fuda-pull-requests-design.md`
and `docs/superpowers/plans/2026-10-30-fuda-pull-requests.md`.
The status of those pull requests (open, draft, merged or closed, CI and
mergeability, watched on GitHub for a while after recording, shown in the task
list and detail, the watch time set in Preferences) is built from
`docs/superpowers/specs/2026-10-31-fuda-pr-status-design.md` and
`docs/superpowers/plans/2026-10-31-fuda-pr-status.md`.
Browser notifications when an agent needs the owner (`GET
/api/v1/agent-sessions/attention`, the "Notify when an agent needs you"
preference) are built from
`docs/superpowers/specs/2026-10-31-fuda-agent-notifications-design.md` and
`docs/superpowers/plans/2026-10-31-fuda-agent-notifications.md`.
Starting agents on Todo tasks automatically during set hours (weekly windows,
a project and a limit on working agents, chosen in Preferences) is built from
`docs/superpowers/specs/2026-11-01-fuda-agent-auto-start-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-auto-start.md`.
Server-wide defaults for the agent Model, Effort and Mode (Preferences,
`[agent] model/effort/mode`, `FUDA_AGENT_*`), which prefill the Start agent
dialog, are built from
`docs/superpowers/specs/2026-11-01-fuda-agent-defaults-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-defaults.md`.
Context and plan usage in the Agent tab (the activity bar, now always shown,
with Ctx, 5h and 7d meters, and plan usage kept as the newest value on the
session row and served by `GET /api/v1/agent-sessions/rate-limit`) are built
from `docs/superpowers/specs/2026-11-01-fuda-agent-usage-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-usage.md`.
The check that rewrites refine's open questions so each reads on its own (a
cheap second Claude call, the check model in Preferences) is built from
`docs/superpowers/specs/2026-11-01-fuda-refine-blank-check-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-refine-blank-check.md`.
Applying refine results automatically (a per-project setting, default on, with
a review marker and "Mark reviewed" instead of Apply) is built from
`docs/superpowers/specs/2026-11-01-fuda-refine-auto-apply-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-refine-auto-apply.md`.
Reactions to the pull requests of agent sessions (rerunning failed CI once,
asking the session to fix CI or resolve a conflict, giving up with a Needs you
reason after two tries) are built from
`docs/superpowers/specs/2026-11-01-fuda-pr-reactions-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-pr-reactions.md`.
Starting refine on its own for backlog tasks left unedited for a while (a
per-project setting, default off, the wait and the number of runs per
30 seconds set in Preferences) is built from
`docs/superpowers/specs/2026-11-01-fuda-refine-auto-start-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-refine-auto-start.md`.
Opening long agent conversations from their newest events and loading older ones
on scroll (the events API `before` and `latest`, gzipped API responses) is built
from `docs/superpowers/specs/2026-11-01-fuda-agent-tail-load-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-tail-load.md`.
Web Push (a push notification when an agent session needs you, is waiting
for your turn or failed, delivered with every tab closed; a per-browser
switch and quiet hours in Preferences; `push.subject` / `FUDA_PUSH_SUBJECT`)
is built from `docs/superpowers/specs/2026-11-01-fuda-web-push-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-web-push.md`.
Resuming agent sessions automatically after the Claude usage limit resets (the
resume time read from the limit event, a card in the Agent tab, the time next
to the list badge, `[agent] auto_resume`, Usage limit and Resumed push
notifications) is built from
`docs/superpowers/specs/2026-11-01-fuda-agent-auto-resume-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-auto-resume.md`.
Forcing agent auto start on or off for 1 to 24 hours whatever the windows say
(`PUT`/`DELETE /api/v1/agent-auto-start/override`, Preferences and the command
palette) is built from
`docs/superpowers/specs/2026-11-01-fuda-agent-auto-start-override-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-auto-start-override.md`.
Refine completion notifications sent as Web Push (the same push switch, quiet
hours and attended close as the agent ones; the tab no longer raises its own
notification) are built from
`docs/superpowers/specs/2026-11-02-fuda-refine-push-design.md` and
`docs/superpowers/plans/2026-11-02-fuda-refine-push.md`.
Copying git-ignored local files (such as secrets or local config) from a
project's repository into each agent worktree when a session starts or is
recreated (a per-project `agent_local_files` list of patterns, edited in the
project's Settings section or with `--agent-local-file` on the CLI) is built
from `docs/superpowers/specs/2026-11-01-fuda-agent-local-files-design.md` and
`docs/superpowers/plans/2026-11-01-fuda-agent-local-files.md`.
Merge and finish answering at once and running in the background, with a
history of background jobs, is built from
`docs/superpowers/specs/2026-11-02-fuda-async-finish-design.md` and
`docs/superpowers/plans/2026-11-02-fuda-async-finish.md`.
Refine reading a snapshot of `origin`'s default branch instead of the local
checkout, and seeing related tasks with their pull request states, is built
from `docs/superpowers/specs/2026-11-02-fuda-refine-origin-design.md` and
`docs/superpowers/plans/2026-11-02-fuda-refine-origin.md`.
Project chats (Ask: talking with a read-only Claude Code agent about a
project's tasks and repository, from the Rail, the phone button, the command
palette or `Shift+Q`, kept in a list per project) are built from
`docs/superpowers/specs/2026-11-02-fuda-project-chat-design.md` and
`docs/superpowers/plans/2026-11-02-fuda-project-chat.md`.
Asking about one task (an Ask tab in the task detail, `q`, entry buttons on
the Refine objection and in the task header, chats that carry the task and
cannot start it or overwrite its title or body while a Refine proposal is
running or waiting to be applied) is built from
`docs/superpowers/specs/2026-11-03-fuda-task-ask-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-task-ask.md`.
Merging the pull requests of agent sessions without finishing them (a "Merge"
button next to "Merge and finish", `POST /api/v1/tasks/{id}/merge`) is built
from `docs/superpowers/specs/2026-11-02-fuda-agent-merge-only-design.md` and
`docs/superpowers/plans/2026-11-02-fuda-agent-merge-only.md`.
Image attachments in agent messages (a picker, drop and paste in the input
box, downscaling in the browser, images stored as files under the data dir and
shown in the conversation, images the agent prints shown too) are built from
`docs/superpowers/specs/2026-11-02-fuda-agent-images-design.md` and
`docs/superpowers/plans/2026-11-02-fuda-agent-images.md`.
Restarting an idle agent session so claude reads its startup-only settings
again (a "Restart" button in the activity bar, `POST
/api/v1/agent-sessions/{sid}/restart`, and the `restart_agent_session` MCP tool
that restarts after the current turn) is built from
`docs/superpowers/specs/2026-11-03-fuda-agent-restart-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-agent-restart.md`.
Reply suggestions (buttons above the message box for the numbered options in an
agent's last message, one tap sends the choice, and the agent system prompt
telling Claude Code to ask with AskUserQuestion) are built from
`docs/superpowers/specs/2026-11-03-fuda-reply-suggestions-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-reply-suggestions.md`.
Web fonts (an optional stylesheet URL for the text and monospace fonts in
Preferences, loaded as a link in the head, with an error when it fails and the
fonts cached for offline use) are built from
`docs/superpowers/specs/2026-11-03-fuda-web-fonts-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-web-fonts.md`.
Labels (project-scoped tags on tasks with a color and description, the `label:`
filter, a Labels page and a picker in the task detail) are built from
`docs/superpowers/specs/2026-11-03-fuda-labels-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-labels.md`.
Start agent answering at once and bringing the session up in the background as
a `start` job (the Agent tab opens on the `starting` session, a failure goes to
the job history, a task comment and the failed badge, and the auto start
scheduler stays synchronous) is built from
`docs/superpowers/specs/2026-11-03-fuda-async-start-design.md` and
`docs/superpowers/plans/2026-11-03-fuda-async-start.md`.

## Stack

- Go 1.26 (pinned in `.mise.toml`), module `github.com/ksoichiro/fuda`.
- SQLite via `modernc.org/sqlite` (pure Go), goose migrations, chi +
  Huma v2 (OpenAPI generated from handlers), official MCP Go SDK, cobra.
- Web UI: React 19 + TypeScript + Vite in `web/`, embedded in the binary.

Exact versions are listed in the plan header. Do not downgrade them.

## Layout

```
cmd/fuda/        main
cmd/fuda-preview/ per-worktree preview servers and their proxy
internal/cli/    cobra commands (HTTP client only, never opens the DB)
internal/client/ typed HTTP client shared by CLI, MCP and tests
internal/server/ HTTP API (Huma), MCP endpoint, static files
internal/store/  SQLite, migrations, all business rules in transactions
internal/model/  domain types and request structs
internal/query/  filter language parser
internal/rank/   fractional-index ordering keys
internal/mcp/    MCP tools and resources (built over internal/client)
internal/preview/ preview state, ports, proxy and sweep
internal/agent/ agent sessions: manager, host process, stream parser, worktrees, gh
internal/push/ Web Push: VAPID, payload, quiet hours and sender
plugins/         Claude Code plugin (MCP server, hook, skill)
.claude-plugin/  plugin marketplace manifest
deploy/          launchd plist, tailscale serve notes
docs/            specs and plans
```

## Commands

```
make build   # bin/fuda (runs make web first)
make web     # build the web UI into internal/webui/dist
make test    # go test -race ./...
make lint    # golangci-lint run
make seed    # demo data into an empty server (FUDA_URL, default :3832)
make web-e2e # build, then Playwright flows against a seeded throwaway server
make web-size # gzipped entry bundle budget (256000 bytes)
make preview # start or refresh this worktree's preview server, print its URL
make preview-stop # stop this worktree's preview server
make ci      # Go lint + test, web lint + test, openapi-check; same as GitHub Actions
pnpm --dir web dev                 # Vite on 127.0.0.1:5173, proxies /api and /mcp to :3832
./bin/fuda server run              # local server on 127.0.0.1:3832
FUDA_DATA_DIR=$(mktemp -d) ./bin/fuda server run   # throwaway database
```

## Rules

- Test first. Each plan task names its tests; write them, see them fail,
  implement, see them pass, commit. Never disable or weaken a failing
  test to get green; stop and report instead.
- Only `fuda server run` opens the SQLite file. Everything else talks
  HTTP. Do not add a second code path to the database.
- Business rules live in `internal/store` inside transactions; HTTP
  handlers only map requests and errors. `store.ErrNotFound`,
  `ErrConflict`, `ErrInvalid` map to 404, 409, 422.
- Task types are labels with no behavior. Status semantics come from the
  fixed `category`, never from the status name.
- Every write carries an actor (`X-Fuda-Actor`). When you call the API as
  an agent, send your own name (for example `claude-code`).
- Commits: English, Conventional Commits (`feat(store): ...`,
  `fix(cli): ...`, `docs: ...`). Files end with a newline. Comments
  explain why, not what.
- When the owner should try a change, run `make preview` in your worktree
  (`make preview TASK=<task ID>` when you work on a fuda task, so the
  preview shows the ID next to the worktree name; later runs keep it)
  and paste the printed URL into the chat twice: as a Markdown link and in
  a code block. Some chat clients (Paseo) cut a bare URL at the `:8443`
  port, which leaves it unclickable. Rerun it after further changes,
  there is no need to stop it: archiving the Paseo workspace removes the
  worktree, and the proxy removes its preview within a minute. Run it like the other make targets (outside
  the sandbox in Claude Code) so the server outlives the session and can
  write `~/.local/share/fuda-preview`. See `deploy/README.md` ("Previews").
- Do not start the next plan task, commit, or push without being asked,
  unless the operator has explicitly delegated a run of tasks.

## Decisions not to reopen

These were settled in the design conversation; see the spec for the
reasoning.

- Single process owns SQLite; CLI and MCP are HTTP clients.
- Priority label (P0 to P3) and manual rank are separate concepts.
- Parent/child tree is separate from the undirected `related` link.
- The task list is flat (one row per task); children appear in the
  detail view.
- Tracker IDs are never written into the repositories fuda tracks; agents
  record commit SHAs as comments and PRs with `link_pull_request` on the
  task instead.
- TLS is terminated by `tailscale serve`; the server binds to localhost.
