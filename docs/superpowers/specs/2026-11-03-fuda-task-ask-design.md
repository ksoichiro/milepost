# fuda task ask: asking an agent about one task before work starts

Date: 2026-11-03. Status: approved by the owner on 2026-11-03.

Extends the project chat design (`2026-11-02-fuda-project-chat-design.md`,
"chat" below), which in turn extends the agent sessions design
(`2026-10-31-fuda-agent-sessions-design.md`). It also touches the refine
design (`2026-10-25-fuda-refine-design.md`) and its objection design
(`2026-10-30-fuda-refine-objection-design.md`). Those documents still apply
unless this one says otherwise.

An earlier draft of this document built a separate "ask" session kind with
its own detached worktree. It was withdrawn on 2026-11-03 when the project
chat turned out to be merged already: it is a read-only conversation with an
agent, in the project's main checkout, with fuda's tools. This design only
adds what a chat about one task needs on top of it.

## 1. Intent

Before a task is implemented the owner sometimes wants to question it: what
exactly contradicts what in a Refine `conflict` objection, whether the task
is still needed, what the code looks like around it. Today:

- Refine is one non-interactive run. It leaves `**[TBD: ...]**` blanks
  instead of asking (refine design, section 1), and a `conflict` objection
  only says what contradicts what (objection design 3.1). Nothing lets the
  owner dig deeper.
- Open questions are answered by the owner alone, no AI is involved.
- An agent session works on the task in its own worktree and moves it to
  `in_progress`: the wrong shape for "just check this task".
- A project chat can answer anything about the project, but it starts blank,
  lives on another page, and nothing connects it to the task, so the agent
  does not know which task is meant and may even start it.

This design lets the owner start a chat **about one task** from the task
itself (and from a Refine objection), with the task and the objection
already in the agent's hands, and keeps the agent from starting the work or
overwriting a task that Refine is still handling.

## 2. Goals, non-goals, anti-goals

### Goals

- Start a chat from a task's detail ("Ask" tab) and from a Refine card with
  an objection, with the task named in the agent's instructions and the
  objection in the first prompt.
- Read the conversation, answer cards, continue it later, as for any chat.
- Let the agent comment on the task, rewrite its body, title and priority,
  and register and link follow-up tasks, with fuda's tools.
- Keep the agent from moving the task to an `in_progress` status, and from
  rewriting the body or title while Refine is pending or running for it.
- Keep these chats out of everything that counts task work (badges, auto
  start, Merge and finish), as chats already are.

### Non-goals

- Changing code. When the conversation shows that code must change, the owner
  starts a normal agent session on the task. A chat is never promoted to one
  (owner's decision, 2026-11-03).
- A new Refine mode, or a multi-turn Refine. Refine stays one run.
- Answering open questions with the AI on its own. The agent explains and
  recommends; it fills a blank only after the owner decides. (Changed on
  2026-12-13 by `2026-12-13-fuda-decision-tasks-design.md`: it was a
  non-goal before.)
- A worktree, a branch or a different permission model for these chats. They
  run as project chats do (chat design 4.3 and 4.4).

### Anti-goals

- Anything that makes a task chat look like an implementation session: a
  badge on the task row, a `Working` state in the task list, a status change.
- Changing how existing task sessions or project chats behave.
- Writing task IDs into the tracked repository (main design 4.12). The
  agent's instructions already repeat the rule.

## 3. Constraints

- Everything in the chat design holds: a chat is an agent session of `kind =
  chat`, runs in the project's `repo_path`, has the write tools denied and
  the chat's permission mode (`auto` since chat design 4.4 changed), and is
  never `finished`.
- Task-keyed code treats a session with a `task_id` as a task session. The
  chat design relies on chats having no `task_id`, so that every query keyed
  by task never matches a chat. A task chat must keep that property, which is
  why the link to its task is a separate column (4.1) and not `task_id`.
- The agent loads the owner's normal Claude Code setup, including the fuda
  plugin and its `fuda-workflow` skill, which tells agents to move a task to
  an `in_progress` status when starting work. The rule that stops that is on
  the server (4.4).

## 4. Decisions

### 4.1 Data model

`agent_sessions` gains `subject_task_id TEXT NULL REFERENCES tasks(id) ON
DELETE SET NULL`, added with a plain `ALTER TABLE ... ADD COLUMN` (a nullable
column with no default needs no table rebuild). It is set only for chats
started about a task. `task_id` stays NULL for them, so every existing
reader keyed by `task_id` is untouched. Deleting the task clears the column,
and the chat remains an ordinary project chat. The model type
`AgentSession` and its API form gain the field (the shape, a task ID string
or a nested object with the display ID and title, is the builder's choice, as
long as the web can link to the task).

### 4.2 Starting

`POST /api/v1/projects/{prefix}/chats` (chat design 4.2) takes an optional
`task`: a display ID. When given, it must belong to the project (422
otherwise) and sets `subject_task_id`.

- The title of the chat is the first line of the prompt, as for any chat
  (chat design 4.2).
- Several chats about one task may exist, and may run at the same time (my
  call, as for project chats). The Ask tab shows them newest first.
- Like a project chat, the call runs `claude` in `repo_path`. Before it, the
  server runs `git fetch origin` there and ignores a failure (my call). A
  fetch does not touch the working tree, and it lets the agent compare with
  `origin/HEAD` for the newest state of the default branch. The owner's
  first idea, "update main and read it", is answered this way without
  changing the owner's checkout.
- No task comment, no activity row for `agent_session.started` beyond what a
  chat writes today, and no status change. A conversation is not work on the
  task.

### 4.3 The agent's instructions for a task chat

The chat's `append_system_prompt` (chat design 4.5) gets, for a chat with a
subject, an extra block (English, the project's reply language as there):

1. This chat is about task `<display ID>` titled `<title>`. Read it with
   `get_task` (or `fuda task show`) before answering, including its
   comments and the newest Refine proposal and objection.
2. The purpose is to check and improve the task's content, not to do the
   task. Do not move the task to an `in_progress` status, whatever the
   workflow skill says about starting work.
3. Reflect the outcome by updating the task with `update_task` (body, title,
   priority) and write what changed and why as a comment. If the update is
   refused because Refine is pending or running for the task, leave the
   result as a comment only.
4. If the conversation shows that code must change, say so and tell the
   owner to start an agent session. Do not start the work.

The first user message is the prompt from the web: it is prefilled with a
short request, the task, and (when started from a Refine card) the
objection's kind and reason. The owner can edit it before starting.

### 4.4 Rules enforced by the server

The agent ID reaches the server with each write (4.5). When it names a chat
whose `subject_task_id` is the task being changed:

- A change that moves the task to a status of category `in_progress` fails
  with `ErrInvalid` (422): "A chat about a task cannot start work on it".
  Any other status change is allowed (for example `waiting`, or `canceled`
  when the owner asks for it).
- A change of `body` or `title` fails with `ErrConflict` (409): "A Refine
  proposal is pending for this task", when the newest refinement is
  `running` (so that a result cannot land over the rewrite), or is
  `succeeded`, not dismissed and not yet applied (a proposal still waiting
  for Apply). The check is made at write time. An auto-applied result that
  only awaits "Mark reviewed" does not block (my call: `refine_pending` is
  true for it too, but its text is already the task's body, and blocking
  would stop the main use, rewriting the task after a `conflict` objection).
  Priority, comments, links and creating tasks are never blocked by it
  (Refine does not touch them).

Writes by this chat to other tasks, and writes by project chats and task
sessions, are not restricted by this section (my call: it keeps the change
small, and the chat's own instructions already tell the agent not to start
work).

The rules sit in `UpdateTask`, the only store function that changes a
status, title or body for a caller (`MoveTask` only re-ranks, and Refine's
Apply reaches `updateTaskTx` directly, so neither is affected), so every
HTTP handler that edits a task is covered. A caller that
cannot carry the header (4.5) is not covered, which is accepted. The error
text reaches the agent through the existing error mapping of the MCP tools
and the CLI, and a test pins that the message is readable there.

### 4.5 Telling the server which agent writes

Today the agent ID (`FUDA_AGENT_ID`) reaches the server only inside the body
of a PR link (pull requests design 3.3). The shared HTTP client
(`internal/client`, used by the stdio MCP server and the CLI) sends it as the
request header `X-Milepost-Agent` on every request when the variable is set (my
call). The server puts it into the request context, and `UpdateTask` reads it
from there. The server only
trusts a value that names an existing chat session. A spoofed header or a
nested process without the variable is accepted as out of scope: the token
already limits who can write, and these rules protect against the agent's
own mistakes, not against the owner. The host's own client does not send it.

### 4.6 UI

Labels are English like the rest of the web UI.

- **Tab.** The task detail gets an "Ask" tab beside "Detail" and "Agent". It
  is always visible, since it is also how the first chat is started. The
  tab appears next to "Agent" in the same bar, which today shows only when
  the task has sessions: the bar now always shows. The URL carries
  `?tab=ask`, optionally with `session=<id>`. `q` switches to it (free today
  and `Shift+Q` is taken by the project chat) and the shortcut overlay
  lists it. The default tab does not change.
- **Content.** With no chat about the task, the tab shows a short
  explanation ("Ask questions about this task. The agent reads the task and
  the repository and can comment on and update the task. It does not start
  work."), the prefilled prompt box, a collapsed Model and Effort row (the
  choices of the project chat form) and "Start" (`Cmd+Enter`). With chats,
  it shows the newest one in the conversation view of the project chat
  (extracted from `AgentTab` as chat design 4.7 prescribes), a select to
  switch to older ones and a "New chat" button. Delete and rename work as in
  the chat list.
- **Entries.** A button "Ask about this" on a Refine card that has an
  objection opens the tab with the prompt prefilled, including the
  objection. The task header has no such button. It is a shortcut:
  the tab is the one place the conversation lives (owner's choice,
  2026-11-03).
- **Project Ask page.** Task chats also appear in the project's chat list
  (they are chats of the project). A row shows the task's ID as a small
  label that links to the task's Ask tab. Opening the row from the list
  shows the conversation there as for any chat.
- **Badges.** A task chat never changes the task row's badge (`agent_state`
  looks at task sessions only, chat design 4.6). Its approvals and failures
  notify as chat sessions do (chat design 4.9). A needs-you state also shows
  on the Ask tab's label.
- **Availability.** The tab shows the same unavailable message as the Agent
  tab when agent sessions are unavailable (chat design 4.8). A project
  without `repo_path` shows the chat's hint to set it.

### 4.7 What does not change

Task sessions, the Agent tab, the task row's `agent_state`, the working-agent
limit and auto start, Merge and finish, PR reactions, auto resume and the
sweepers: all already ignore chats (chat design 4.3, 4.6) and keep doing so,
since `task_id` stays NULL.

### 4.8 Documentation

- `AGENTS.md` status paragraph and the README's "Ask" section: one paragraph
  each. The sessions and chat designs get a one-line pointer here.
- `plugins/fuda/skills/fuda-workflow` needs no change (4.4 is on the
  server). If the builder finds the skill's step wording makes the agent
  fight the rule in practice, one line goes there.

## 5. What the owner decided

- The mechanism is the existing agent-session and project-chat machinery,
  not a multi-turn Refine and not a separate feature (2026-11-03). After the
  merged project chat was found, the owner chose to build on it.
- The entry is an "Ask" tab in the task detail, with shortcuts from the
  Refine card and the header (2026-11-03).
- Read-only toward the repository, no worktree, in the way a project chat
  is (2026-11-03). Code changes start a normal implementation session and a
  chat is never promoted (2026-11-03).
- The task status is not moved when the chat starts (2026-10-31), and the
  agent may not move it to `in_progress` (2026-11-03).
- The agent may comment on, rewrite and link tasks (2026-11-03). A direct
  body rewrite is the normal way to reflect the result (2026-10-31). With a
  pending Refine proposal only a comment is left (2026-11-03). No new tool
  that makes a Refine proposal is added (2026-11-03).

The rest of section 4 is the designer's call and may be changed in review.

## 6. Left to the builder

Check these against the real code and tools before relying on them:

- That a chat with `subject_task_id` set and `task_id` NULL passes through
  every reader of `agent_sessions` as a plain chat, and that the new column
  is scanned wherever `scanAgentSession` is used.
- Whether any path other than `UpdateTask` (the Paseo start, the agent start
  and finish, Refine's Apply) can change a status in a way the rule of 4.4
  should cover. The owner's own actions must stay unrestricted.
- How the web finds the chats of a task: a filter on the project's chat list
  (`GET /api/v1/projects/{prefix}/chats?task=<display ID>`), resolved to the
  internal ID on the server, is the expected shape.
- Approval cards: a chat first ran in `manual` mode, so `update_task` and
  `add_comment` each showed a card unless the owner's own Claude Code settings
  allowed them. They are allowed tools now, and chats run in `auto`
  (chat design 4.4).
- That the stdio MCP server and the CLI inherit `FUDA_AGENT_ID` in a chat
  (the host sets it for every session), and that the plugin's MCP tools write
  through the shared client.
- That the Refine card has the task and refinement at hand for the button
  and that the card's layout takes a third button on a phone.

Free to choose: the wording of the instructions block and of the prompt
prefill, the shape of the `subject` field in the API, styling of the tab and
the task label, and the number of chats shown before "older".
