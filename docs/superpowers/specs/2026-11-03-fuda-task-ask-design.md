# fuda task ask: asking an AI about a task before work starts

Date: 2026-11-03. Status: draft, waiting for the owner's review.

Extends the agent sessions design (`2026-10-31-fuda-agent-sessions-design.md`),
the refine design (`2026-10-25-fuda-refine-design.md`), its objection design
(`2026-10-30-fuda-refine-objection-design.md`) and the agent plugin design
(`2026-10-29-fuda-agent-plugin-design.md`). Those documents still apply
unless this one says otherwise.

## 1. Intent

Before a task is implemented the owner sometimes wants to question it:
what exactly contradicts what in a Refine `conflict` objection, whether the
task is still needed, what the code looks like around it. Today nothing in
fuda lets the owner ask:

- Refine is one non-interactive run. It leaves `**[TBD: ...]**` blanks
  instead of asking and is explicitly not a conversation (refine design,
  section 1). A `conflict` objection only says what contradicts what
  (objection design 3.1), and nothing lets the owner dig deeper.
- Open questions are answered by the owner alone, no AI is involved.
- An agent session can talk, but it creates a git worktree and moves the
  task to `in_progress` (agent sessions design 4.5, 4.7). That is the
  wrong shape for "just check this task".

This design adds an **Ask session**: a conversation with a Claude Code
agent about the task itself. It can read the repository and use fuda's
tools to comment on and rewrite the task. It cannot implement anything and
does not touch the task's status.

The owner's reason (2026-10-31): the refine result sometimes needs a closer
look, and that is a different job from implementing the task.

## 2. Goals, non-goals, anti-goals

### Goals

- Start a conversation about a task from fuda, before and without any
  implementation.
- Ask about a Refine objection with its text already in the prompt, and
  end with the task body updated.
- Read the repository (current `origin/HEAD`) while answering.
- Use fuda's MCP tools in the conversation: read the task, comment on it,
  rewrite its body, title and priority, register and link follow-up tasks.
- Be clearly different from an implementation session in the UI.
- Reuse the agent session machinery: host process, stored events,
  conversation view, approval and question cards, notifications, usage
  meters, resume.

### Non-goals

- Changing code, committing, opening PRs, merging. When the conversation
  shows that code must change, the owner starts a normal agent session.
  An Ask session is never promoted to one (owner's decision, 2026-11-03).
- A new Refine mode or a multi-turn Refine. Refine stays one run.
- Answering open questions with the AI. Open questions keep their
  front-end-only flow.
- Worktrees with branches for Ask sessions.

### Anti-goals

- An Ask session that moves the task to `in_progress`, or that changes the
  list badge so that the owner mistakes it for a working implementation.
- An Ask session that blocks or counts against implementation sessions:
  the one-session-per-task 409, the auto start limit on working agents,
  and Merge and finish.
- Touching the owner's main checkout (no `git pull`, checkout or reset
  there).
- Writing task IDs into the tracked repository (main design 4.12). The
  Ask prompt must repeat that rule.

## 3. Constraints

- Everything in agent sessions design section 3 holds (login shell
  environment, `Setsid` host, Claude Max sign-in only, token-protected
  endpoints, only the server opens SQLite).
- The agent loads the owner's normal Claude Code setup, including the fuda
  plugin, so the fuda MCP tools and the `fuda-workflow` skill are present.
  That skill tells agents to move a task to an `in_progress` status when
  starting work. In an Ask session that instruction must not take effect
  (4.5).
- The owner's main checkout may be dirty or on another branch. It is not
  a safe place to read from or to update.

## 4. Decisions

### 4.1 Kind

`agent_sessions` gains `kind` (`implement` default, `ask`), migrated with
the default so existing rows are `implement`. An Ask session uses the same
states, events, host and endpoints as any session. Everything below says
where it differs. Where this document is silent, an Ask session behaves
like an implementation session.

### 4.2 Starting an Ask session

`POST /api/v1/tasks/{id}/agent-sessions` takes `kind` (default
`implement`). For `ask`:

1. The same project checks as a start (`repo_path` set, directory exists),
   no 409 for another session on the task, no lock shared with
   implementation starts. At most one live (`starting`, `running`,
   `requires_action` or `idle`) Ask session per task, with a 409
   otherwise. A `stopped` or `failed` Ask session is not live: it is
   continued by sending a message (4.7), or left behind by starting a new
   one.
2. The worktree is a detached, read-only checkout (4.3). The task's status
   does not change. No "Started agent session" comment is written (a
   conversation is not work on the task). The activity row
   `agent_session.started` is written with `kind` in its value.
3. The prompt is built from a template, not the launch template of
   implementation sessions: it states that this is an Ask session, quotes
   the task ID and title and tells the agent to read the task with
   `get_task`. When the task's newest refinement has an objection that is
   not dismissed, its kind and reason are included and named as the
   likely subject. The owner can edit the prompt before starting, as in
   the start dialog.
4. Model, effort and mode selects as in the start dialog, with the
   server-wide defaults. The modes offered are `auto` and `manual`,
   defaulting to the server default for agents when that is one of them,
   else `auto`. `plan` is not offered (my call): plan mode stops tool
   execution, which would include fuda's write tools (`add_comment`,
   `update_task`) that are the point of this feature. The tools given to
   the agent exclude file writes (4.4).

### 4.3 Repository access

- The server runs `git fetch origin` in the project's repository (a
  failure is logged and ignored, as for implementation starts).
- It creates `<worktree root>/<prefix>/ask-<generated name>` with
  `git worktree add --detach <path> <origin/HEAD, else HEAD>`. The
  directory and the detached state mean there is no branch to name,
  merge or delete. The commit is recorded in the `host/start` event.
- The agent runs in that directory. The owner's main checkout is not
  touched. (The owner's first idea was to refresh main and read it. A
  detached worktree of `origin/HEAD` gives the same files without the
  risk of a dirty or foreign branch. The owner approved this on
  2026-11-03.)
- The worktree is removed with `git worktree remove --force` when the host
  of the session has ended (stop, idle timeout, failure, task deletion),
  since an Ask session cannot hold changes worth keeping. Continuing a
  session whose worktree is gone creates a fresh one from the newest
  `origin/HEAD`, with a `host/worktree` event, and resumes the claude
  conversation.

### 4.4 What the agent may do

- Allowed: reading the repository (Read, Grep, Glob, and Bash for
  read-only commands), and every fuda MCP tool except the ones listed in
  4.5.
- Not allowed: Edit, Write, NotebookEdit. They are passed to claude as
  disallowed tools. The permission mode is never `acceptEdits` or
  `bypassPermissions`. Anything else that would write (for example Bash
  commands that modify files) still goes through the normal approval card
  and the prompt tells the agent not to ask for it. Because the directory
  is a throwaway detached worktree, such a write cannot reach the owner's
  branches either way.
- The builder must check against the real claude which flags give exactly
  this, since the plan mode and tool filters differ between versions
  (section 6).

### 4.5 No status changes, enforced on the server

- The host sets `FUDA_AGENT_ID` as today and also `FUDA_AGENT_KIND=ask` in
  the environment of the agent.
- The shared HTTP client (`internal/client`, used by the stdio MCP
  server and the CLI) sends the agent ID with every write when
  `FUDA_AGENT_ID` is set (my call: a request header, `X-Fuda-Agent`, next
  to `X-Fuda-Actor`). The server looks the ID up and treats the request as
  an Ask session's only when it names an existing Ask session that is not
  `finished` (my call). The header can be spoofed, which is accepted: the
  token already limits who can write, and the rules guard an agent against
  its own mistakes, not against the owner. A nested process that does not
  inherit the environment is not covered either, and that is accepted too.
  When the ID belongs to an Ask session, the store rejects any change that moves
  the task to a status whose category is `in_progress` with `ErrInvalid`
  (422) and the message "An Ask session cannot start work on a task". All
  other status changes are allowed (for example to a `waiting` status, or
  `canceled` if the owner asks for it in the conversation).
- The Ask prompt also says not to change the status to `in_progress` and
  not to follow the part of the workflow skill that does so. The server
  check is the rule, the prompt only prevents wasted calls.
- Creating tasks and links is allowed and follows the plugin's normal
  rules (search first, link to the task, Japanese or the project's
  language).

### 4.6 Reflecting the answer in the task

- By default the agent updates the task body directly with `update_task`
  (owner's decision, 2026-10-31, as in the auto-apply design of refine).
  It records what it changed and why as a comment.
- When the task cannot take a direct rewrite because a Refine proposal is
  pending (the task's `refine_pending` is true) or a refine run is in
  progress (its newest refinement is `running`, so that an auto-applied
  result cannot land over the rewrite), the agent does not rewrite the body. It leaves the result as a
  comment only (owner's decision, 2026-11-03). The prompt states this
  rule, and the server enforces it: `update_task` with a `body` or `title`
  from an Ask session is rejected with 409 (`ErrConflict`) and the message
  "A Refine proposal is pending for this task" in that case. The check
  happens at write time only. Priority, comments, links and new tasks are
  never blocked by it (my call: Refine does not touch them).
- No new MCP tool is added in this design. (The owner considered a tool
  that creates a Refine proposal and chose the comment instead.)

### 4.7 UI

Labels are English like the rest of the web UI.

- **Tab.** The task detail gets an "Ask" tab next to "Detail" and "Agent".
  It is always visible (the Agent tab appears only when sessions exist, but
  Ask is also how the first Ask session starts). The URL carries
  `?tab=ask`. A key switches to it (my call: `q`, to be checked for
  conflicts) and the shortcut overlay lists it.
- **Past sessions.** The tab works like the Agent tab: it shows the newest
  Ask session, with a select to switch to older ones when there are
  several (my call). Sending a message to a `stopped` or `failed` session
  continues it (resume, 4.3), and "Start new" begins a fresh conversation.
  Both stay possible after the owner is done, since the conversation is
  kept like any session's.
- **Start.** With no Ask session the tab shows a short explanation
  ("Ask questions about this task. Read-only: no worktree, status
  unchanged."), the prompt box prefilled as in 4.2 and a "Start" button
  with the model, effort and mode selects. `Cmd+Enter` starts.
- **Conversation.** The same view as the Agent tab (messages, tool lines,
  cards, activity bar with usage meters, input box). A grey banner above
  it reads "Ask session: read-only, task status unchanged". When the
  worktree is gone, the next message continues the session (4.3) and the
  send button reads "Continue" as in the Agent tab.
- **Entries.** A button "Ask about this" on the Refine card, beside the
  objection, and one in the task header menu both open the Ask tab with
  the prompt prefilled. They are shortcuts. The tab is the one place the
  conversation lives (owner's choice of the tab, 2026-11-03). The only key
  is `q` (above).
- **Badge.** An Ask session never shows the Working, Your turn or Failed
  badge of the list row's `agent_state`: `agent_state` is computed from
  `implement` sessions only. A needs-you state of an Ask session (an
  approval or a question waiting) is shown on the tab label only and still
  triggers the notifications for agent sessions, since the agent waits on
  the owner. A list-level indicator for Ask is out of scope.
- **Agent tab.** It lists `implement` sessions only. The session select
  of the Agent tab never contains Ask sessions.
- **Availability.** The tab shows the same unavailable message as the
  Agent tab when `GET /api/v1/agent-sessions/status` says agent sessions
  are unavailable.

### 4.8 What does not count Ask sessions

- The 409 for a second live session of the task (agent sessions design
  4.7).
- The auto start limit on working agents and the auto start choice of
  tasks (auto start design).
- Merge and finish: its PR list and the list of sessions to finish and
  clean up (agent sessions design 4.10). An Ask session is never
  finished by it. It is cleaned up as in 4.3.
- PR reactions (CI rerun, fix requests): Ask sessions have no PR.

Background jobs that do apply to Ask sessions (my call), with the same
timings: the idle timeout, the sweep of sessions whose host vanished
(at start and every 30 seconds), auto resume after the Claude usage limit
(it recreates the worktree first, 4.3), and stopping hosts when a task is
deleted. The worktree removal of 4.3 is one function, called from every one
of those paths and from the host's normal exit, so no path leaks a
worktree. The log and spool retention applies as for any session.
- The session list in the Detail tab and `TaskDetail.agent_sessions`
  stay unchanged for implementation sessions. Ask sessions are returned in
  a separate `ask_sessions` list, newest first, without events.

### 4.9 Documentation and the workflow skill

- `fuda-workflow` and the MCP instructions get one line: when the
  environment has `FUDA_AGENT_KIND=ask`, do not move the task to
  `in_progress`. This keeps the instruction and the server rule aligned.
- `AGENTS.md` status and `README.md` when merged.

## 5. What the owner decided

- The mechanism is the agent session machinery with a new kind, not a
  multi-turn Refine and not a separate feature (2026-11-03).
- The entry is an "Ask" tab, with shortcuts from the Refine card and the
  header (2026-11-03).
- Reading the repository is read-only against the latest main, via a
  detached worktree of `origin/HEAD` (2026-11-03). A writing session needs a
  normal implementation session.
- The task status is not moved at start (2026-10-31) and the agent may not
  move it to `in_progress` (2026-11-03).
- The agent may comment on, rewrite and link tasks (2026-11-03). A direct
  body rewrite is the normal way to reflect the result (2026-10-31). With a
  pending Refine proposal only a comment is left (2026-11-03).
- An Ask session is never promoted to an implementation session. Code
  changes start a new implementation session (2026-11-03).

The rest of section 4 is the designer's call and may be changed in review.

## 6. Left to the builder

Check these against the real tools before relying on them:

- Which claude flags give "read the repository and use MCP tools, never
  write files" (disallowed tools, plan mode, or both), and that the fuda
  MCP tools still work with them in print mode.
- How the agent ID reaches the server on writes from the stdio MCP server
  and the CLI today (pull requests design 3.3 sends it for PR links only).
  Add the header for the other writes. If the HTTP API cannot tell an
  agent's write from the owner's, the status rule in 4.5 and the pending
  rule in 4.6 apply only to requests that carry an Ask session's ID.
- That `git worktree add --detach` and `git worktree remove --force` behave
  as 4.3 expects in the project's repositories, including ones with
  submodules or a missing `origin`.
- That the notifications for sessions needing the owner treat an Ask
  session the same, and whether Web Push text should say "Ask".

Free to choose:

- The Ask prompt wording (English, with the language rule from the
  plugin) and the start explanation text.
- Key bindings other than the ones marked "my call".
- The shape of `ask_sessions` in the task detail response.
- Styling of the tab and the banner, following the Agent tab.
