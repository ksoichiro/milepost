# fuda project launch: from an inbox idea to a running PoC in one Ask chat

Date: 2026-12-20. Status: decided with the owner in the task, built the same day.

Extends the undertakings design (`2026-11-19-fuda-undertakings-design.md`), the
repoless chat design (`2026-11-21-fuda-repoless-chat-design.md`), the inbox
design (`2026-11-11-fuda-inbox-design.md`, sections 4 and 8) and the decision
tasks design (`2026-12-13-fuda-decision-tasks-design.md`). Those still apply
unless this one says otherwise.

## 1. Intent

Projects started in milepost follow the same path: write the idea in the inbox,
refine it, research and talk it through in Ask, pick a working name, create the
milepost project and its repository, register implementation tasks, build.
Each step was done by hand and the steps did not connect:

- Ask could research and split a task but stopped at "create a project": there
  was no tool for it, and the MCP instructions said "Do not create a project
  unasked".
- A new project is created with Refine auto start and Agent auto start off,
  and both need a repository, which is created separately in Settings. When
  the owner forgot either, nothing moved.
- The undertakings design hands implementation to projects that already have
  a repository. Creating the place for the work was in no design.
- Splitting a young project into many small tasks with strict dependencies
  left them waiting on the owner: small check tasks piled up open while the
  real question, whether to go on at all, was never asked.

This design lets one Ask chat on the idea task carry the idea to a project with
a repository and one task that builds the whole PoC, and puts the "go on?"
question first once the PoC runs.

## 2. Decisions

The owner chose the recommended option of each open question in the task.

1. **The flow is the Ask chat of the idea task, extended** (not a wizard
   screen). Research and discussion already happen there, the undertaking map
   and summaries keep the state, and a wizard would send the owner back and
   forth between screens and the chat.
2. **Projects made by the flow start with Refine auto start and Agent auto start
   on**, so a forgotten setup cannot stall the work.
3. **The repository is a local `git init`** made by the existing Create
   repository (inbox design 8.2: `integration = local-merge`, no remote). No
   GitHub repository is created. The owner can add a remote later.
4. **The PoC is one task**, the "launch task". It is done when the PoC scope in
   its body runs end to end and is merged, and its final comment says how to run
   it and what is left out. Checks the owner should make go into that final
   comment as a list, not into separate tasks.
5. **After the PoC the first item is a decision**: go on, change direction or
   stop. Only after it is decided does the Ask chat split the full build into
   tasks.

## 3. Where the flow is offered

The launch steps are part of the chat instructions (`chat_prompt.tmpl`) of a
chat about a task in a project **without a repository**: the inbox and
planning projects. A task in a project with a repository already has a place,
so its chats do not get them. The instructions are read on every start and
resume, so the steps apply whenever the owner asks, early or after a long
conversation. Nothing marks a task as an idea: the agent follows the steps when
the owner asks to turn the task into a project.

No work kind is used. A kind needs the owner to add a preset and opt the inbox
into it first, and forgetting setup is one of the problems this design solves.

## 4. The `create_project` MCP tool

A new tool of the milepost MCP server:

- Input: `prefix` (required, the project key, `[A-Z][A-Z0-9]{1,9}`), `name`
  (required), `description`, `refine_language` (empty means the server
  default).
- It calls `POST /api/v1/project-launches`, which creates the project, runs
  Create repository with no URL (git init under the repos directory), then sets
  `refine_auto_start` and `agent_auto_start` to true. These need a repository, so
  they come last. It is one endpoint so that an Ask chat on a runner can use it
  without getting the general project settings (remote runner design 8.2).
- The three steps are not one transaction. When the repository step fails the
  project stays without a repository and the tool returns an error that says
  so and names what to fix (Settings, Create repository). It does not delete
  the project: deleting is left to the owner.
- A prefix in use is 409 from the server, returned as an error, so the agent
  picks another name with the owner.
- The tool's description says to call it only when the owner asked for a
  project. The MCP instructions change "Do not create a project unasked" to
  the same rule, naming the tool.

The tool is in `host.ChatMilepostTools`, so an Ask chat calls it without an
approval card. That list holds tools whose effect can be undone: a project can
be archived, and the repository directory is kept and does no harm. The chat
instructions make the agent confirm with the owner before calling it (section
5, step 3), which is the approval that counts. Task sessions get it like every
other tool. The scoped OAuth server (`NewScopedServer`) does not: it has no
project management at all.

## 5. The steps the chat follows

When the owner asks to make the task a project, the agent:

1. **Checks the ground.** If research or the scope is still thin, it says what
   is missing and offers to settle it first. The owner may go on anyway.
2. **Names it.** It proposes three candidates, each with a prefix and a name,
   checks `list_projects` for prefixes in use, and asks the owner to pick one
   with AskUserQuestion. The owner may type their own.
3. **Confirms.** It states what will be created: the project (prefix, name,
   description), a local git repository with no remote, Refine auto start and
   Agent auto start on, the task moving there, and the launch task. It asks the
   owner to confirm with AskUserQuestion.
4. **Creates.** It calls `create_project`.
5. **Moves the idea task** to the new project with `move_task_to_project`. The
   chat moves with it (repoless chat design 3.6), and its next resume runs in
   the new repository. The idea task stays the root of the map.
6. **Registers the launch task** as a child of the idea task, in the new
   project, with a status of category `todo`. Its body holds what was learned
   and decided, the PoC scope and what is out of scope, and the done
   condition of decision 4, with these rules for the agent that builds it:
   build the whole scope in one task without splitting it; do not register
   check tasks, list them in the final comment instead; register only work
   outside the PoC scope as tasks.
7. **Records.** It sets the idea task's summary to "Launched as <prefix>: PoC in
   <launch task ID>" and comments what was created.
8. **Hands over.** It tells the owner the new project and the launch task, and
   that Agent auto start picks the task up in the auto start hours, or that the
   owner can press Start agent on it now.

After the PoC (decision 5): when the owner comes back to the idea task's Ask
chat and says the PoC is done, the agent first creates a decision item as a
child of the idea task ("go on, change direction or stop"), with the PoC's
final comment and the owner's checks as input, and settles it with the owner as
the decision tasks design describes. Only when the decision is to go on does
it split the full build into tasks. When it is to stop, the agent says the
owner can archive the project.

## 6. How the owner uses it

1. **Write the idea** as an inbox task, as before. Refine it by hand if you
   want a cleaner body.
2. **Open the task's Ask tab** and talk it through: research, scope, risks. The
   form says that the agent can turn the task into a project when you ask.
3. **Ask for a project** in the same chat, in your own words ("make this a
   project"). The agent checks that the scope is clear enough, then offers
   three names. Pick one from the question card or type your own.
4. **Confirm** what will be created in the next card. The agent creates the
   project and its local repository, turns on Refine and Agent auto start,
   moves the idea task there and registers one launch task for the PoC. It
   does not write code, open a pull request or create a GitHub repository.
5. **Start the PoC**: press Start agent on the launch task, or let Agent auto
   start pick it up in its hours. The agent builds the whole PoC in that one
   task and merges it to the local `main`. Its final comment says how to run
   the PoC and lists what you should check.
6. **Decide whether to go on**: try the PoC, then open the idea task's Ask tab
   again and say the PoC is done. The agent asks first whether to go on,
   change direction or stop, records your decision, and only then splits the
   full build into tasks.

When done, the idea task's summary names the project and the launch task. Close
the launch task yourself once you have checked the PoC.

## 7. Web

The Ask form of a task in a project without a repository adds one sentence to
its hint: the agent can turn the task into a new project with a repository and
a PoC task when you ask. No new screen, button or setting.

## 8. Not changed

- Plain project chats and chats about tasks in projects with a repository.
- Create repository in Settings, and the New project dialog.
- Inbox sorting. A task with an open chat is already not sorted automatically
  (repoless chat design 3.5), so it cannot be moved away while the flow runs.
- Refine auto start may refine the moved idea task once if Refine never ran on
  it (it is a backlog task in a project that now opts in). That is harmless
  and is left as is. The launch task is created in `todo`, so Refine does not
  pick it up.
- The milepost workflow skill (`plugins/milepost/skills/milepost-workflow/SKILL.md`)
  is an agent instruction file and is not changed here.

## 9. Not covered (separate tasks)

- Agents started automatically that stop on permission requests, so the next
  piece of work does not start.
- Starting a task blocked by another as soon as the blocker is done, without
  waiting for the auto start hours.
- Tidying up the open check tasks of the htdr project and deciding whether to
  go on with it.
