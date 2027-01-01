---
name: milepost-workflow
description: Use when the user mentions a milepost task ID (such as ABC-12), asks to work on, register, or update milepost tasks, or when a session is ending with unfinished work that should be recorded in milepost.
---

# milepost workflow

milepost is the user's issue tracker. The always-on rules (which project, which language,
what never to write into repositories) come from the instructions of the
milepost MCP server, so follow those and do not restate them here. This skill
covers the task lifecycle.

Tools are named by short name below. Use whichever form your client
exposes for the milepost MCP server.

## Status semantics

Status names vary per project. Decide by the status `category`
(`backlog`, `todo`, `in_progress`, `waiting`, `done`, `canceled`), never by
the name. Call `list_statuses` to see which statuses map to which category.
`waiting` means the task is open but blocked on someone outside, such as an
answer to a question or feedback from a user.

## Starting work on a task

1. Call `get_task` with the ID. Read the body, comments, parent, and
   linked tasks before acting.
2. Move it to a status whose category is `in_progress` with
   `update_task`, unless it already is in one. If it is in a `waiting`
   status, ask the user first whether the wait is over.
3. If the task is unclear, ask the user before starting.

## During the work

- Record progress and decisions with `add_comment`: findings, the chosen
  approach, blockers, and anything a later reader would need. To attach
  screenshots or other images, pass the paths of local files in `images`
  (the body may then be empty). `update_comment` (with `task_id`) and
  `update_task` take `images` too and add them after the existing ones.
- Fix a wrong comment you wrote with `update_comment` (or delete it with
  `delete_comment`) instead of adding a correcting comment. The comment ID is
  shown in `get_task`. Only the author can change a comment, and refine
  proposal comments cannot be changed.
- Record commit SHAs as comments once they exist. Record each pull request
  with `link_pull_request` right after creating it, not as a comment.
  When pull requests are not used (the project merges locally, or there is
  no PR), call `record_branch` for your branch instead, once the work is
  committed. Still comment the commit SHAs.
- When you find follow-up work, a known issue, or something the user said
  to do later, run `search_tasks` first. If a task already covers it, add
  a comment there. Otherwise call `create_task` in the project for the
  current repository. When the new task came out of the task you are
  working on, pass the source task's ID in `related_to` of `create_task`
  (several IDs from any project are allowed) and name the source
  task in the new task's body. A reader of the new task (the owner
  triaging, or refine) cannot see where it came from otherwise. Use
  `link_tasks` only to relate tasks that already exist.
- Write a follow-up task so that refine is not needed: a short title that
  says what to do, and a body under headings that fit (for a bug: summary,
  steps, expected and actual; otherwise: purpose, what is known, what to
  do). Give known facts such as file paths, observed behavior and decisions
  with their reasons. Do not guess, and leave out what the implementer can
  decide while working (names, internal conditions).
- Choose the status by whether an agent may pick the task up on its own.
  When the work is clear, needs no decision from the owner and has a low
  priority (adding or fixing a test, a documentation fix, a small bug whose
  cause and place are known), pass a status of category `todo` (see
  `list_statuses`) to `create_task`. When something is left for the owner to
  decide, keep the default Backlog status and write each open point in the
  body as `**[TBD: question]**`, translated to the task language. The owner
  sees each question alone as one line of the Open questions list, without
  the body, so write it to be answerable by itself: name the thing it asks
  about (file, screen, setting, command) instead of pointing with "the
  above", "this" or "it", write every option of a choice by name and mark
  the recommended one with "(recommended)" right after its name, and never
  ask about what the implementer can decide while building it. Tell the
  owner which you chose and why.
- When the owner can only decide after looking at a result of the work, such
  as screenshots of two layouts, write the point as
  `**[Ask during work: question]**`, in Japanese as
  `**[実行中に確認: question]**`. Use one of these two phrases and no other
  translation. The same rules for the question hold. It does not have to be
  answered before the work starts, so it alone does not keep a task in
  Backlog.
- When the task you work on has such a marker, do the work up to the point
  where there is something to look at, prepare the material (screenshots, a
  comparison) and ask the owner. Do not settle it yourself, also when the
  question marks a recommendation. Then replace the marker in the body with
  `**question:** answer` through `update_task`. While one is left, the
  completion record is `needs-owner`, never `done`.
- Use `update_task` for title, body, priority, or status changes the
  user asked for.
- Labels: `list_labels` shows a project's labels. Add or remove labels with
  `add_labels` and `remove_labels` of `update_task`, which keep the task's
  other labels (`labels` replaces them all), or pass `labels` to
  `create_task`. Only existing labels can be used: an unknown name is an
  error, and creating labels is left to the owner. A label that has the
  name of a work kind changes the instructions agents get for the task, so
  add one only when the user asks. Filter by label with `label:` in
  `list_tasks`.
- Recording a decision: when the goal of a task is a decision (for example
  it carries the `decision` label), the record lives in milepost. Once the
  owner has decided, add a comment with the decision and its reason, set a
  one-line `summary` with `update_task` (what was decided and why), and move
  the task to a `done` category status unless this is your own session's task
  (see "Finishing"). Do not write the decision into a file or a pull request.
  Then run `search_tasks` for an existing task that has to act on it
  (children, related and blocking tasks first). If one exists, comment on it
  and update its body. Only when none exists, create an implementation task
  in the project of the repository it changes, related to the decision task
  (`related_to`). State the decision in the body as
  "Decision (source: title of the decision task)". When the decision changes
  a design document, the pull request of that implementation task updates it.
- MCP servers, `CLAUDE.md`, plugins and hooks are read only when the
  session starts. You cannot restart your own session: after you or the
  owner changed one of them, say so and ask the owner to press Restart in
  the Agent tab. Do not work around this.
- When the work cannot go on until someone outside answers, and the user
  agrees to wait, move the task to a `waiting` status and comment what it
  waits for.

## Finishing

- Make sure every pull request is recorded with `link_pull_request` (or, when
  pull requests are not used, the branch with `record_branch`), then
  add a final comment summarizing what was done, with commit SHAs.
- Move the task to a `done` category status only when the user says the
  work is done. A merged PR or passing tests alone is not enough. When the
  work seems finished, say so and ask.
- The owner's visual check happens after the merge. Do not wait for it before
  merging or finishing your part. When a check is still open (for example your
  verification line is `skip`), say what the owner should look at, leave the
  task in its `in_progress` status after the merge and let the owner close it.
- Use a `canceled` category status only when the user decides to drop the
  task.
- Inside a task session hosted by milepost (the Agent tab), you cannot close your
  own task: moving it to `done` or `canceled` would stop your own session, so
  the server refuses with 409. Do not ask whether to mark it Done and do not
  call `update_task` for it. When the work is finished, record the pull
  request or branch and the final comment, then tell the owner it is
  finished and that they can close it with Merge and finish in the Agent tab
  (or by changing the status). Do not retry after a 409. Outside such a
  session the rules above apply unchanged.
- In such a session, also write a completion record: one line, alone on its
  line, in a comment on your task, as the last thing you do.

  ```
  Completion: done
  Completion: needs-owner <what the owner has to do or decide>
  ```

  Write `done` only when the work the task asks for is complete and nothing is
  asked of the owner: no permission, no answer, no look, no manual step.
  Otherwise write `needs-owner` and name what is left. A deploy or a push of
  the main branch that the owner does as a routine is not a request, unless
  your task depends on it. Do not write `done` before the merge while a merge
  still needs the owner's confirmation. A project can let milepost close
  merged tasks on this record, so a wrong `done` closes the task and removes
  its worktree. The newest record wins. A later message from the owner or a
  new session makes it void: write it again when you finish that work.

## Changes to agent instructions

Never merge a branch or pull request that changes what agents are told or
allowed to do: `CLAUDE.md`, `AGENTS.md`, `.claude/**`, `**/SKILL.md`,
`**/hooks/**`, `.codex/**` by default (the project can set its own list under
"Agent instruction paths"). This covers `git merge`, `git pull`, `gh pr merge` and the
local merge in the repository's own rules. Tell the owner which files change
and stop until they confirm. The `milepost agent guard` hook denies such a merge,
and Merge and Merge and finish in the web UI ask the owner to confirm. Run the
merge with `MILEPOST_ALLOW_INSTRUCTION_CHANGES=1` in front only when the owner
explicitly says to let it through.

## End of session

Do this before you merge a pull request or report the work as finished, not
after. That report is the end of the session. List unfinished items: work left
half done, deferred follow-ups, known issues, and anything your report calls
"not done yet" or "left as is". Register each one with `create_task`
(or a comment on an existing task). Do not ask the owner whether to
register them: register them first (Backlog when a decision is needed), then
report. Write and set the status of each as described under
"During the work". Writing an item in a plan, a checklist, a PR body or a
comment on your own task is not registering it: it needs its own task, or a
comment on an existing task that covers it. Name the registered task IDs in
your report.

## CLI fallback

If the MCP tools are not available, use the `milepost` CLI, which talks to the
same server. Pass `--actor claude-code` (or set `MILEPOST_ACTOR`) so writes
carry your name.

```
milepost task show ABC-12
milepost task list -p ABC
milepost search "query"
milepost task create -p ABC "Title" --body "Details"
milepost task update ABC-12 --status "In Progress"
milepost comment add ABC-12 -m "Progress note"
milepost comment add ABC-12 --image shot.png        # text may be empty
milepost comment edit <COMMENT-ID> --task ABC-12 --image shot.png
milepost task update ABC-12 --image shot.png        # description images
milepost comment list ABC-12
milepost label list -p ABC
milepost task update ABC-12 --add-label bug --remove-label docs
milepost task create -p ABC "Title" --label bug
milepost pr add ABC-12 <PR URL>
milepost project show ABC
```
