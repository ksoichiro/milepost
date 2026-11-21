# fuda Ask without a repository

Status: approved by the owner on 2026-11-21. This refines the project chat
design (`2026-11-02-fuda-project-chat-design.md`, section 3), the inbox design
(`2026-11-11-fuda-inbox-design.md`, sections 4.4 and 5.4) and the undertakings
design (`2026-11-19-fuda-undertakings-design.md`, section 2), and wins where
they differ.

## 1. Intent

An idea is often first written down as an inbox task and then worked out in
its Ask tab. The inbox cannot have a repository (inbox design 3.1), and a
project made for planning may not have one yet, but Ask refused to start
without `repo_path` (422) and the form pointed to Settings, a dead end in the
inbox.

## 2. Why the restriction existed, and why it can go

- A chat ran in the project's main checkout. With no checkout the host would
  run claude in the server's own working directory, outside anything the chat
  is confined to. An empty directory of the chat's own, as the help chat
  already uses (`2026-11-13-fuda-help-chat-design.md`), keeps that boundary.
- Without a repository there seemed to be nothing to ask about. Working out a
  task only needs the fuda tools.
- The inbox keeps no repository because a repository invites agent sessions,
  which do implementation work. A chat implements nothing and has the file
  editing tools removed, so that concern does not apply to it.

## 3. Decisions

### 3.1 Scope

Every project without `repo_path` can use Ask, not only the inbox. The
mechanism is the same, and a special case for the inbox would be one more rule.
A project whose `repo_path` is set but is not a directory on the server is
still refused (422): that is a broken setting, not a choice.

All entry points use the same start and resume code, so all of them are
covered: the Rail, the task's Ask tab, "Ask about this" on a Refine objection,
the Ask buttons of Open questions, "Ask about this project" in the command
palette, `Shift+Q`, the phone's floating button, Claude Code and Codex.

### 3.2 Working directory

A chat of a project without a repository runs in `<data dir>/ask-chat/<project
ID>`, created on start and on every resume. One directory per project keeps
what an approved Bash command leaves in one project's chats away from the
others. It holds no `CLAUDE.md` and no project skills. The directory is chosen
when the host starts, as the repository is: a project that gets a repository
later runs its chats there from the next resume on.

A chat about a task still gets the repositories of the other projects in its
map as `--add-dir` (undertakings design 4.3).

### 3.3 Instructions

The chat instructions say that the project has no repository, that the working
directory is empty, and that the agent works with fuda's tasks only. The rule
to judge progress from the repository and its git history, and the purpose
"check the task against the repository", are replaced by their task-only
versions. The rest is unchanged.

### 3.4 Web

The form is no longer disabled for a project without `repo_path`, and the hint
to set it in Settings is gone. The form and the Ask tab say in one sentence
that the project has no repository and that the agent reads and writes its
tasks only.

### 3.5 Automatic sorting while a chat is open

The inbox sorts a task on its own after `[sort] delay` without edits (inbox
design 5.4), and the agent of an Ask chat edits the task. A task with a chat
about it that is not stopped, failed or done is not a candidate for an
automatic sort, nor for a sign-in retry of one. "Sort" by hand still runs.

### 3.6 Moving a task with its chats

When a task moves to another project (by hand or by a sort), the chats about it
(`subject_task_id`) move with it: their `project_id` becomes the target's, so
the task's Ask tab keeps showing them. Moving a chat is not a reason to refuse
the move. The next resume runs in the target's working directory. Claude Code
2.1 resumes a conversation by ID from another directory (checked on
2026-11-21), and Codex keeps its threads outside the working directory, so the
conversation continues.

## 4. Not changed

- The inbox still refuses `repo_path`.
- A task session (Start agent) still needs a repository.
- Help chats keep their own directory.
