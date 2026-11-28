# Suggest ideas: a direction-limited proposal chat

A button on the new-chat form of a project's Ask that starts a chat from a
built-in prompt asking the agent for ideas in one direction the owner picked.
It builds on the project chat
([design](2026-11-02-fuda-project-chat-design.md)).

## 1. Goal

Let the owner ask "what could I do next in this repository?" in one click,
without writing a question and without a whole-repository exploration that
burns tokens. The owner narrows the question to one direction first.

## 2. Decisions

- **No new chat kind, no new API.** The button starts an ordinary Ask chat
  (`POST /api/v1/projects/{prefix}/chats`) whose first message is a built-in
  prompt. Reading the repository, reading and writing tasks, duplicate search,
  the ban on editing files, Backend/Model/Effort and the conversation history
  all come from the chat unchanged. The prompt is built in the web client.
- **Placement (owner chose option A).** Only the project's new-chat form
  (`ChatForm`, desktop and phone). Not on the task list toolbar. The help chat
  and the task Ask tab do not show it: they have no project-wide scope.
- **Directions (owner kept the seven).** New features, Usability, Refactoring
  / tech debt, Tests / quality, Performance, Docs, Surprise me. "Surprise me"
  is resolved in the client to one of the other six at random, and the prompt
  names the resulting direction, so the chat shows what was asked.
- **Three ideas per run (owner chose the recommendation).** Ordered by
  recommendation, each with what, why now, and a rough size in 1 to 3 lines.
  Each idea opens by naming the screen, view, command or flow it is about by
  its product name ("the list in the Tasks view", not "the list"). The owner
  asks vaguely on purpose and reads only the chat, so the context the agent
  found while reading must be in the idea itself (owner chose this over fixed
  fields per idea, which would break the 1 to 3 lines, and over a general rule
  in `chat_prompt.tmpl`, which would reach every Ask).
- **Ideas stay in the chat (owner chose option A).** The prompt forbids
  creating tasks while suggesting. The agent first writes the ideas out in
  full in its reply, then calls `AskUserQuestion` once with `multiSelect: true` and one option per idea, so
  the owner picks in the existing question card (checkboxes and Submit)
  instead of typing. Only the selected ideas are created, under the existing
  rule 4 of `chat_prompt.tmpl`. If the agent answers in plain text anyway, the
  owner can still type the choice.
- **Token care.** One direction, a fixed count, and an instruction to start from
  the directory layout, README, design documents and the task list and read
  only what an idea needs. Options (Backend, Model, Effort) apply as usual.
- **Language.** The prompt is English. The reply language is already set by the
  system prompt from the project's `refine_language`.
- **Without a repository** the button stays. The prompt is the same and the
  agent works from the tasks alone, as the chat already does.
- **Fixed prompts.** Editing the prompts in settings is out of scope.

## 3. UI

- `ChatForm` for a project (not help, not a task) shows a "Suggest ideas"
  button beside Send. It toggles a group "Direction" of seven buttons. Choosing
  one starts the chat through `useChatStart.submit` with the built-in prompt.
  The textarea and its draft are untouched. The picker is disabled while
  starting or when starting is blocked (offline, agent unavailable), like Send.
- The command palette has "Suggest ideas for this project" (scoped). It opens
  `/p/{prefix}/ask?new=true&suggest=true`, and the form opens with the picker
  already open.

## 4. Tests

- Unit: the prompt builder (one direction in, limits and no-task-creation
  rule present, Surprise me resolves to a concrete direction), `ChatForm`
  (picker, request body, hidden for help and task forms), the palette command
  and the route search.
- e2e: a flow in `web/e2e/chat.spec.ts` that picks a direction and lands in the
  chat.
