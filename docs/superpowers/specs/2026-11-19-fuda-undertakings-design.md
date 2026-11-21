# fuda undertakings: item summaries and the Ask chat over a task map

Status: decided by the owner's answers on the task (2026-11-19). Builds on
`2026-11-18-fuda-cross-project-tree-design.md` (links across projects and the
map), `2026-11-03-fuda-task-ask-design.md` (the Ask chat) and
`2026-11-11-fuda-inbox-design.md` section 8 (record repositories), which still
apply where this document is silent.

## 1. Goal

An *undertaking* is a piece of work studied for days or weeks before code is
written: understanding the problem, splitting it, asking people, deciding,
then handing implementation to the projects of the repositories involved.
The cross-project tree design made it possible to keep such work as one task
tree and see it as a map. This design completes it so the owner can try it as
a whole:

1. Coming back after days, the owner and the agent see from the map alone
   what is known, what was decided and why, what waits for whom, and what is
   next, without rereading conversations.
2. A conversation can wander to a side issue and come back without losing the
   whole picture, because every start and resume of the conversation reads
   the map again.
3. What the conversation settles is written into the map at once: new items,
   dependencies, questions asked and decisions made.

## 2. Decisions

- **An undertaking is a task, not a kind of project or task.** Nothing marks
  it. Any task can become one: a vague task gets an Ask chat, the chat splits
  it into children, and from then on the task is the root of a map. A task
  starts with no children, so no behavior depends on whether it has some.
- **Item states use the existing status categories**, and a new one-line
  `summary` on every task says what the map row needs to say. `waiting`
  means a question is out: the summary names who was asked what. `done`
  means settled: for a decision the summary states it and the reason. The
  details (the full question, the answer, the discussion) go in comments.
- **The undertaking's conversation is the Ask chat of its root task**,
  extended (section 4). There is no new session kind.
- **Where undertakings live**: any project. A project made for them may
  have a record repository (`Create repository`) to keep notes in, and keeps
  agent auto start off. A chat no longer needs a checkout to run in
  (`2026-11-21-fuda-repoless-chat-design.md`). This is configuration and
  documentation only (section 5).

## 3. Summary

### 3.1 Data

`tasks.summary`: text, not null, default `''`. One line: it is trimmed, may
not contain a line break and is at most 200 characters (422 otherwise). Empty
means none.

- `Task.summary` in every task response, so the map, the list and the agents
  see it.
- Create and update accept `summary`. On update an empty string clears it.
  A change writes an activity row (field `summary`) and is part of the task
  `updated_at`, like the title.
- Export and restore carry it. A snapshot without it restores as empty.
- Full-text search covers it, like the title and body (indexed with the
  title, no new FTS column).

### 3.2 Where it is written

- Web: the task detail shows a one-line "Summary" field under the title,
  edited in place with the same autosave as the title. Placeholder:
  "One line for the map: who was asked what, or what was decided and why".
- CLI: `fuda task create|update --summary <text>`, `--no-summary` clears.
- MCP: `create_task` and `update_task` take `summary`, and `update_task`
  takes `clear_summary` (an empty string means "not given" in the MCP tools).
  The tool descriptions say what it is for.

### 3.3 Where it is shown

- The map (Children section): after the title, in muted text, when set. The
  row keeps one line and truncates.
- The project task list does not show it (the list stays as it is).

## 4. The Ask chat over a map

The Ask chat about a task (task ask design) changes as follows. Plain project
chats and help chats do not change.

### 4.1 The map in the instructions

The chat instructions are built on every start and resume already. For a
chat about a task they now also contain the map: the subject task and every
descendant (cross-project tree design 2.5), one line each, indented by depth:

```
- PLAN-1 [In Progress] Undertaking title: summary
  - PLAN-2 [Waiting] Ask the API team about limits: asked Yamada on 11-18
  - WEB-120 [Todo] Implement the client
```

Each line has the display ID, the status name, the title and, when set, the
summary. With no descendants the map is the subject line alone. Above 200
lines the rest is cut and the instructions say how many were left out and
that `get_task` reads them.

### 4.2 Rules for the agent

The subject part of the chat prompt gains these rules (the existing ones
stay, including never moving the subject to `in_progress`):

- Read the map first. When the owner switches to another item, name it, and
  keep the whole map in mind when coming back.
- Split the task into children when the conversation shows parts: study,
  question and decision items as children in the subject's project,
  implementation and prototype work as children in the project of the
  repository it changes (`create_task` with `parent`). Search for duplicates
  first.
- When a question goes to someone, set the item to a `waiting` status and its
  summary to who was asked what, and comment the full question. When the
  answer comes, comment it and move the item on.
- When something is decided, comment the decision with its reason, set the
  summary to the decision in one line and move the item to a `done` status.
- Use `blocks` for "this must be settled before that starts", across projects
  too.
- Reading and writing tasks of other projects is allowed when they are in the
  map or are created for it. The rule that restricts a chat to its own
  project's tasks applies to plain project chats only.
- Items of the map other than the subject are not moved to `in_progress`
  either: that status means an agent session works on the task.

### 4.3 Reading the repositories of the map

For a chat about a task, the server collects the `repo_path` of every project
that has a task in the map, other than the chat's own project, keeps those
that are directories on the server, and passes them to the host:

- `AgentHostInfo.add_dirs`: the list (empty for other sessions).
- Claude Code: one `--add-dir <path>` each, so reading them needs no
  approval. The write tools stay disabled, as in every chat.
- Codex: nothing to add. Its read-only sandbox already reads outside the
  working directory.

A repository is not fetched or checked out for this. A project whose
repository is not on the server is left out without an error.

What this widens: the paths are only `repo_path` values the owner set, the
write tools stay disabled and Bash still asks for approval. But a child
created in another project adds that repository to what the chat reads
without asking on its next resume, untracked local secret files included,
and Claude Code also loads the project skills of an added directory.

## 5. Documentation

The README gets a section "Undertakings" under "Ask": what an undertaking
is, how to set up a project for them (record repository, auto start off),
how to hang children of other projects under a task, what the map and the
summary show, and how the Ask chat keeps the map. `get_usage_docs` serves the
README, so agents can read it too.

## 6. Not covered

- A list of undertakings across projects. The project task list of the
  project that holds them serves for now.
- A marker that tells an undertaking from a plain task.
- Reading the map from CLI and MCP in one call. The chat gets it in its
  instructions, `get_task` still returns direct children.
- Changing the fuda-workflow skill (a separate task, since it is an agent
  instruction file).
