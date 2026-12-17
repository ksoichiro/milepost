# fuda project chat: asking an agent about a project's tasks and repository

Date: 2026-11-02. Status: approved by the owner on 2026-11-02.

Extends the agent sessions design (`2026-10-31-fuda-agent-sessions-design.md`),
the web design (`2026-10-24-fuda-web-design.md`) and the agent notifications
and Web Push designs. Those documents still apply unless this one says
otherwise. Section numbers such as "sessions 4.3" refer to the agent sessions
design.

Chats about a single task (`2026-11-03-fuda-task-ask-design.md`) extend this design.

## 1. Intent

Every way to talk to an AI in fuda is tied to one task today. Refine rewrites
one task, and an agent session works on one task in its own worktree. The
owner has no place to ask a question about the project as a whole:

- "What should I pick up next?" or "What is left in this milestone?" (a
  question across all the tasks of the project).
- "How far did we get with feature X?" (a question about the repository).
- Both together, for roadmap thinking: compare what is registered with what
  exists in the code, and register or comment on tasks as a result.

This design adds a **project chat**: an AI chat inside a project, like a chat
app, with a list of past chats. Each chat is an agent session of the existing
kind (same host process, same Claude Code invocation, same conversation view
with approval and question cards), with three differences: it belongs to a
project instead of a task, it runs in the project's main checkout instead of
a worktree, and it must not change the repository.

The owner's decisions (task description, 2026-11-01 and 2026-11-02):

- One project per chat, the project that is open.
- A conversation that accepts follow-up questions (an agent session, not a
  single question and answer).
- The agent reads the tasks through fuda's MCP tools when it needs them. The
  server does not paste the task list into the prompt.
- The working directory is the project's `repo_path`.
- The agent does not implement anything. It may create tasks and add
  comments in fuda.
- Chats are kept and can be reopened, like an AI chat app.
- Desktop entry: an "Ask" item in the Rail. Mobile entry: a second
  floating button above the "new task" one.
- Read-only is enforced by denying the write tools and by approval cards
  for everything else (section 4.4). The owner accepted that line.

## 2. Goals, non-goals, anti-goals

### Goals

- Start a chat in a project with a first question, from the Rail, the
  command palette, a shortcut, or the mobile button.
- Read the answer as it streams, ask follow-ups, interrupt, answer approval
  and question cards. Same behavior as the Agent tab.
- Keep every chat, list them newest first with a title and a state, reopen
  one and continue it days later.
- Rename and delete a chat.
- Let the agent read tasks (MCP) and the repository (Read, Grep, Glob, git
  and gh through approved Bash), and create or comment on tasks.
- Work the same from the MacBook browser and the phone.
- Be told (browser notification, Web Push) when a chat waits for an
  approval or an answer, or failed.

### Non-goals (stage 1)

- Chats across several projects.
- Editing or branching past messages, searching across chats (a search box on the chat list was added later: it
  matches the title, the task ID and the conversation text of one list). (Image
  attachments were a non-goal here and were added later: see "Images on the
  first prompt" in the agent images design.)
- A title written by an AI. The title is the start of the first question
  and can be renamed.
- Auto resume after the Claude usage limit (sessions auto-resume design).
  The chat shows the limit message and the owner continues by sending a
  message.
- Showing chats in the task list, in task details, or in the JSON and
  Markdown export. The database backup covers them.
- Notifications for usage limit resets of chats (section 4.9). An answer to
  read does notify.
- A hard guarantee that nothing in the repository can change (anti-goal
  below, section 4.4).

### Anti-goals

- A chat that edits, creates or deletes files in the repository, switches
  its branch, commits or pushes. The agent's job here is to read and to
  keep the tracker up to date.
- Chats that disturb task work: they must not appear in task badges, count
  against the auto start limit of working agents, be touched by Merge and
  finish, or start auto resume.
- Anything that bills beyond the owner's Claude Max subscription (sessions
  section 3 applies unchanged).
- Writing task IDs into the tracked repository. The agent's instructions
  repeat the existing MCP rule (task IDs belong to fuda only).

## 3. Constraints

- Only `fuda server run` opens SQLite (AGENTS.md). Chats use the same host
  process and HTTP paths as task sessions.
- A chat runs in the main checkout, which the owner may also use. It never
  creates a worktree or a branch, so `git worktree` code is not involved.
- A `repo_path` that is set must be a directory on the server (422
  otherwise, as the task start). A project without one runs its chats in an
  empty directory (`2026-11-21-fuda-repoless-chat-design.md`).
- Like task sessions, chat endpoints that run `claude` need the server
  token and `claude` on the machine (`GET /api/v1/agent-sessions/status`).
- The agent loads the owner's normal Claude Code setup (sessions 4.4), so
  the fuda MCP tools exist only if the owner's setup provides them (the
  `fuda` plugin or a user-level MCP server). When they are missing, the
  agent is told to fall back to the `fuda` CLI through Bash, which
  needs approval cards (section 4.5).
- Labels in the UI are English like the rest of the web UI.

## 4. Decisions

### 4.1 Data model

`agent_sessions` gains a kind. A new migration rebuilds the table, because
SQLite cannot drop `NOT NULL` from `task_id` in place:

| column | change |
|---|---|
| task_id | now nullable. `ON DELETE CASCADE` stays |
| project_id | new, `NOT NULL`, `REFERENCES projects(id) ON DELETE CASCADE`. Backfilled from `tasks.project_id` for existing rows |
| kind | new, `task` (default) or `chat` |
| title | new, `TEXT NOT NULL DEFAULT ''`. Used by chats only |
| done_at | added later by its own migration, `TEXT NOT NULL DEFAULT ''`. Set when the owner marks a chat done (see "Done" below). Chats only |

A chat has `kind = 'chat'`, `task_id` NULL, `worktree_path`, `branch` and
`base_commit` empty. Its working directory is not stored: the server reads
the project's current `repo_path` whenever it builds the host info, so a
project whose path was fixed later keeps working. The rebuild keeps
`agent_events` and all indexes (the builder checks that the foreign key from
`agent_events` and the foreign keys pragma survive the rebuild, and that the
down migration deletes chats and restores `NOT NULL`).

Everything keyed by task keeps working for task sessions because chats have
no task: the joins on `tasks`, `loadAgentSessions`, the per-task live-session
check, `AgentStartableTask`, the auto start candidates and the auto resume
queries are inner joins or `task_id = ?` filters that never match a chat.
The builder must still go through every reader of `agent_sessions`
(`scanAgentSession` and `TaskID` in the model first) and make it handle a
NULL `task_id`. `AgentSession` in the API gets `kind`, `project_id`,
`title`, and `task_id` becomes nullable.

Chats are never `finished`: that state belongs to Merge and finish. A chat
whose host ended is `stopped` (or `failed`), and the next message resumes it
(sessions 4.3 and 4.7, without the worktree branch of resume).

Done: since a chat is never finished, a chat that answered reads "Your turn"
and stays in the owner's attention list, even after the idle timeout stopped
it, until the owner has dealt with the answer. The owner marks such a chat
done, like answering "yes" to "did this solve it?". Done
is a record on the chat, not a state: `done_at` is set, the host is stopped
if it is live (the chat becomes `stopped`), and the list keeps the chat in
place with no "Your turn" badge. Sending a message to a done chat resumes it
as for any stopped chat and clears `done_at`. The owner can also reopen a
done chat without a message, which clears `done_at` only. Done does not
hide the other badges: Working, Needs you and Failed still show, since they
describe something happening now.

Activity rows are task rows, so a chat writes none. It does write the event
`agent_session.started` (project id, no task) so that the existing event
stream and its consumers stay in step. The builder checks that a null task
is acceptable there.

### 4.2 API

New:

| method and path | purpose |
|---|---|
| `POST /api/v1/projects/{prefix}/chats` | start a chat: `{"prompt", "model", "effort"}` returns the session |
| `GET /api/v1/projects/{prefix}/chats` | the project's chats, newest activity first, each with `id`, `title`, `state`, `badge` (as the task list's `agent_state`, but empty for `stopped`), `created_at`, `updated_at` (the newest event's time, `created_at` before the first event, never a host heartbeat) |
| `PATCH /api/v1/agent-sessions/{sid}` | rename and/or mark done: `{"title"}` and/or `{"done": true\|false}`. Done stops a live host (4.1). A message to the chat clears done. Chats only (422 for a task session) |
| `DELETE /api/v1/agent-sessions/{sid}` | delete a chat: stop its host if live, delete the row (events cascade) and its spool and log. Chats only |

Start follows sessions 4.7: validate (prompt not blank, project has a
`repo_path` that is a directory), insert the session in `starting`, spawn the
host, wait up to 30 seconds for `system/init`, and on failure mark it
`failed` and return 502 with the log tail. There is no worktree to remove
and no task to move or comment on. An in-memory lock per project is not
needed: several chats may run at once. The title is the first line of the
prompt cut to 80 characters (on a word boundary where possible).

Reused unchanged, by session ID: events (`before`, `latest`, `after`),
`stream` (SSE), `messages`, `answers`, `interrupt`, `status`, `attention`,
`rate-limit`, and the host endpoints. Task-only endpoints answer 422 for a
chat: finish, changes, preview and auto resume. The builder lists every
`/agent-sessions/{sid}/...` handler and decides for each one whether a chat
is valid input.

All of them except reads need the server token, as in sessions 4.14.

### 4.3 Manager and host

- `Manager.StartChat` is the chat twin of `Start`: no worktree, no
  `CopyLocalFiles`, no task bookkeeping. It shares spawning, `waitForInit`
  and failure handling with `Start`. The builder extracts the shared parts
  instead of copying them.
- `resume` for a chat skips the `finished` branch and the worktree checks.
  Instead it checks that the project's `repo_path` still is a directory.
- `HostInfo` for a chat returns the project's `repo_path` as `worktree`
  (the host uses it as the working directory and needs no change for that),
  plus two new fields: `append_system_prompt` (4.5) and `disallowed_tools`
  (4.4). They are empty for task sessions, so those argv stay as they are.
- The host's `ClaudeArgs` adds, when set, `--append-system-prompt <text>` and
  `--disallowedTools <comma separated names>`. Both are passed on every
  start and resume. Claude Code 2.1.x snapshots the system prompt with the
  conversation by default (`--system-prompt-snapshot`), so an existing chat
  keeps the prompt it started with, and passing the flags again on resume is
  harmless.
- Idle timeout, spool, log, sweeper (a chat whose host vanished becomes
  `failed` or `stopped` like any session) and the stop command are shared
  with task sessions.
- Spool and log cleanup (sessions 4.3) also removes the files of a chat that
  has been `stopped` or `failed` for longer than `log_retention`, since a
  chat never becomes `finished`. A later resume starts a new spool numbered
  from the server's `last_seq`, which that mechanism already supports.
- Deleting a chat whose host is gone (no live host, or a live-state row with
  a silent host) deletes at once. Only a live host that does not exit within
  the stop grace gives a retryable 409.
- There is no project delete path today (projects are archived), so there is
  no chat host to stop there.
- Server restarts and `make deploy` leave chat hosts running, as for task
  sessions.

### 4.4 Read-only on the repository

The write tools are removed, the rest is gated by the normal approval cards:

- `--disallowedTools Edit,Write,NotebookEdit,MultiEdit` (the installed
  `claude` lists MultiEdit among its file-writing tools).
- A Claude Code chat runs in the `auto` permission mode
  (`model.ChatPermissionMode`, passed as `--permission-mode auto` on every start
  and resume). Reading with Read, Grep and Glob needs no approval. Bash runs
  when Claude Code's classifier allows it, and a command it does not allow
  goes through a `can_use_tool` card, as do the fuda tools that delete or
  restart. The mode is not offered in the chat's start form. A chat whose row
  still says `manual` (started before this change) resumes in `auto` too: the
  host info sets the mode, not the row. A Codex chat keeps its read-only
  sandbox and a help chat keeps `manual` (it denies Bash and asks for nothing).
- Chats used to run in `manual`. Counting the approval requests of all chats
  (from 2026-12-03, 133 requests) showed that most cards came from Bash
  commands Claude Code could not check statically (variables, loops, quoting,
  `cd` then `git`), not from missing allow rules, and 41 of them were never
  answered: the chat sat waiting while the owner was away. Prefix allow rules
  cannot match those commands, so the mode changed instead.
- A Claude Code chat also gets `ChatCommandInstruction`
  (`internal/agent/chat_command_prompt.txt`) after its rules: read and search
  with Read, Grep and Glob, run one simple Bash command per call without
  variables, loops, heredocs or `cd`, and read a saved large tool result with
  Read. Those are the shapes the classifier can check.
- The fuda tools that read or edit are passed as `--allowedTools`, so they run
  without a card: `list_projects`, `list_tasks`, `search_tasks`, `get_task`,
  `list_milestones`, `list_statuses`, `list_task_types`, `create_task`,
  `update_task`, `move_task`, `move_task_to_project`, `add_comment`,
  `update_comment`, `link_tasks`, `unlink_tasks`, `link_pull_request`,
  `record_branch`, `create_milestone`, `update_milestone`. Everything in fuda
  can be edited back, so these need no gate. `delete_task`, `delete_comment`,
  `delete_milestone` (not undoable, a task delete takes its comments and links
  along) and `restart_agent_session` (affects the running session) keep their
  card. One list (`host.ChatFudaTools`) feeds both Claude's `--allowedTools`
  and Codex's `enabled_tools`; Codex never asks, so it simply cannot call the
  tools left out. The chat loads the owner's
  own settings, so both names are listed: `mcp__plugin_fuda_fuda__*` and
  `mcp__fuda__*`. `allowed_tools` in the host info carries them, empty for a
  task session.
- The system prompt (4.5) says the same in words.

This is not a hard guarantee: an approved Bash command can change files. The
owner reads the card before approving, and that is the line the owner
accepted. Plan mode was considered and rejected, because it asks to leave
plan mode before any tool that changes something, including fuda's
create-task tool.

### 4.5 The agent's instructions

`append_system_prompt` is built by the server from the project, in English,
with the project's `refine_language` named as the language for replies and
for the text of tasks and comments (falling back to the server default as the
MCP instructions do). It tells the agent:

1. It is answering the owner's questions about project `<name>` (prefix
   `<PREFIX>`), whose repository is the working directory.
2. Read tasks through the fuda MCP tools (`list_tasks`, `search_tasks`,
   `get_task`, `list_milestones`) restricted to this project. If those tools
   are not available, use the `fuda` CLI (`fuda task list -p <PREFIX>`).
3. Judge implementation status from the repository and git history, not
   from task statuses alone, and say how sure it is.
4. Do not implement, edit files, commit, change branches or push. Creating
   tasks and adding comments in fuda is allowed when it follows from the
   conversation. Search for duplicates first, and say what was created.
5. Task IDs belong to fuda only: never write them into the repository.
6. Answer the question that was asked. For roadmap questions, give a
   recommendation and the reason, not a survey.

The text lives in one Go template next to the manager, with a test that
renders it, like refine's prompt templates. The wording is the builder's to
polish.

### 4.6 States, badge and the task list

Chat sessions use the same states and the same `system/session_state_changed`
handling (sessions 4.6) except that `finished` never occurs and a successful
`result` while the chat has background work follows the same rule as task
sessions. The chat list shows the badge: Working, Needs you, Your turn,
Failed, or nothing for `stopped` after a normal end and for a chat marked
done (4.1).

The task list's `agent_state`, the tab default, the "Start agent" button
state and the auto start scheduler (candidates and the limit on working
agents) look at task sessions only. The working-agent limit counts task
sessions only, because chats are driven by the owner and idle most of the
time (my call).

### 4.7 Web UI

Routes: `/p/$prefix/ask` (chat list and the new-chat form) and
`/p/$prefix/ask/$sessionId` (one chat). A fourth section "Ask" in the Rail,
between Milestones and Settings, with a speech bubble icon, active on both
routes.

Desktop (two panes inside the content area):

- Left pane, about 240px: "New chat" button, then the chats newest first
  with title, relative time and the state badge. A row's menu has Rename,
  Mark done (Reopen for a done chat) and Delete (confirm). The selected chat is highlighted. The list refetches
  every 10 seconds while any chat is working or needs the owner, and when a
  turn ends, like the task list.
- Right pane: the conversation of the selected chat, or the new-chat form
  when none is selected ("New chat" or an empty project), headed "Ask about <project name> project": a large text area
  ("Ask about this project"), `Cmd+Enter` to send, and a collapsed
  "Options" row with Model and Effort selects. Their choices are remembered
  per device with the existing helpers in `choices.ts`, separately from the
  task start dialog's, and the server-wide defaults prefill them as in the
  agent defaults design. Sending shows a "Starting…" state until the first
  event (up to 30 seconds), then navigates to the chat's route.
- The conversation is the existing one: timeline, permission and question
  cards, activity bar with Interrupt and the usage meters, message box,
  older events loaded on scroll. The builder extracts these pieces out of
  `AgentTab` into a component that takes a session and a toolbar slot, and
  `AgentTab` keeps its toolbar (Preview, Copy path, Changes, Merge and
  finish). The chat's toolbar shows the title (click to rename), the state
  label ("Done" for a done chat that is not running), a Mark done / Reopen
  button and a Delete button. Actions that run commands are hidden offline
  and when agent sessions are unavailable, as in the Agent tab.
- Tool lines for MCP tools such as `mcp__fuda__create_task` read as a short
  summary (the builder extends `toolSummary.ts` for tools it does not know
  and keeps the fallback).

Phone (under 768px):

- `/ask` is the list full screen with a "New chat" button at the top.
  Opening a chat shows the conversation full screen with a back arrow and
  the title in the header. The new-chat form is full screen too, at
  `/p/<prefix>/ask?new=true`.
- Like the task's Ask and Agent tabs, the Ask screen fills the window below
  the top bar and only the pane scrolls: the timeline of an open chat (its
  toolbar and the dock stay put), or the list under its heading and the
  "New chat" button. The page itself has nothing to scroll, with the bar at
  the top or the bottom. The help chats share the screen and the rule.
- The owner's choice: a second floating button above the existing "new
  task" one. It is a 48px circle, the same size as the "new task" button, with the
  speech bubble icon and the accessible name "Ask about this project". It
  shows on the Tasks list and Milestones pages and is hidden when the task
  detail is open (the rule the existing button follows) and on the Ask
  pages. It opens the new-chat form. On the Tasks list it sits 12px above
  the New task button. The New task button exists on the Tasks list only, so
  on Milestones the Ask button takes the bottom slot, 16px from the bottom
  and the right.

- The rail is hidden on the phone, so the top bar's project menu (the phone
  replacement for the rail) has an "Ask" item between Milestones and
  Settings, like the rail. It opens the chat list (`/p/<prefix>/ask`), so
  the history is one tap away from every page. The floating button stays as
  it is: it starts a new chat, which is a different action.

Other entries:

- Command palette: "Ask about this project" (opens the new-chat form of the
  current project) and, when chats exist, "Open chat: <title>" for the most
  recent few.
- Keyboard shortcut `Shift+Q` opens the new-chat form (my call: free today,
  the builder checks against the shortcut table and the overlay).

### 4.8 Availability

Same as sessions 4.14. When agent sessions are unavailable the Ask page
shows the reason from `GET /api/v1/agent-sessions/status` and keeps the
list readable. A project without `repo_path` shows "Set the repository path
in Settings to ask about the repository" with a link, and the form is
disabled.

### 4.9 Notifications

Chats take part in `GET /api/v1/agent-sessions/attention`, the browser
notifications and Web Push, with these rules:

- A chat notifies when it needs an approval or an answer, when it failed,
  and when its answer arrives ("Your turn: <PREFIX> Ask", or "Your turn:
  Help" for a chat about fuda, which has no project). The owner often asks
  a question and leaves, and forgets the answer, so an answer to read counts
  as waiting for the owner: the rail's Ask badge, the bell list, the app icon
  badge and the Ask tab's badge count it. It does not notify for usage
  limit resets.
- That wait ends when the chat is marked done or the owner sends the next
  message (it works again). Opening the chat does not end it, so a chat that
  was seen and not dealt with stays. It also stays after the idle timeout
  stopped the host. Chats that were already stopped when this was added were
  marked done by the migration, so they do not all appear at once.
- `AgentAttention` gains `kind` (`task` or `chat`). For a chat,
  `display_id` is empty, `title` is the chat's title, and the client opens
  `/p/<prefix>/ask/<session id>` instead of the task.
- Attention is the newest not-finished session per task today. For chats it
  is each live chat on its own.
- The before and after comparison that decides whether to push (the
  store's `attentionOf` calls) must work for a session without a task. The
  builder adds a by-session variant and keeps the task one.
- Payload texts say "Chat" instead of the task ID, for example "Needs you:
  <title>".

### 4.10 Documentation and testing

- Sessions design: one line that project chats extend the table (4.2) and
  skip the worktree parts. Main design section 2 already notes that the
  in-app chat non-goal was replaced by agent sessions: add that project
  chat is the project-level counterpart.
- `README.md`: a short "Ask" section. `AGENTS.md` status: one paragraph.
  `deploy/README.md` needs nothing new.
- Tests first, per AGENTS.md. Go: migration up and down with existing rows,
  store (chat create, list, rename, delete, null `task_id` readers,
  attention, auto start and `agent_state` unaffected), manager with the
  stub claude (`internal/agent/stubclaude`), host argv with the two new
  flags, system prompt template, server handlers (422s for task-only
  endpoints, token checks). Web: Rail item, list and form, conversation
  reuse (the existing `AgentTab` tests must pass unchanged), phone button
  visibility, palette entries. `make web-e2e`: start a chat with the stub,
  answer an approval card, reopen it from the list, rename, delete.
- The two new flags are pinned by a unit test of the host's `ClaudeArgs`
  and by the manager's host-info tests (the stub claude ignores unknown
  flags), and the stub lets a preview exercise the whole flow without a
  real agent (sessions 4.16). The owner tries a real chat after merge and
  `make deploy`.

## 5. What the owner decided

- Scope: one project per chat. Agent-style conversation. Tasks read through
  MCP when needed. Working directory is `repo_path`. No implementation,
  but task creation and comments are allowed. Chats are saved and can be
  revisited.
- Read-only line: deny the write tools, approval cards for the rest.
- Entry points: "Ask" in the Rail on desktop, and a second floating button
  above the "new task" one on the phone. The proposed command palette entry
  stands.

The rest of section 4 is the designer's call and may be changed in review.
The calls most worth a look are marked "my call": chats do not count
against the auto start limit, no auto resume,
`Shift+Q`, the permission mode not being selectable, and a title taken from
the first question.

## 6. Left to the builder

Check against the real tools before relying on them:

- Claude Code's flag names and tool names: `--append-system-prompt`,
  `--disallowedTools` and the write tools' names (4.3, 4.4), whether they
  have to be passed again on `--resume`, and that a denied tool produces a
  clear tool error in the stream rather than a stall.
- That the default permission mode with `--permission-prompt-tool stdio`
  lets Read, Grep, Glob and the owner's allowed MCP tools run without a
  card, and sends `can_use_tool` for Bash and for fuda's write tools.
- That the table rebuild migration keeps `agent_events` intact and works
  with goose's transaction and the foreign keys pragma.
- Every reader of `agent_sessions` and of `AgentSession` (Go and the
  generated OpenAPI types in `web/src/api/schema.d.ts`) copes with a null
  `task_id`.
- What `queryAgentSessions(WHERE state IN liveStates ...)` at store/agent.go
  is used for (sweeping, limits) and that chats are handled correctly
  there.

Free to choose: the title cut, relative time format, styling of the list and
form (follow the Milestones page and the Agent tab), the exact wording of the
system prompt and of errors, and the number of recent chats in the palette.
