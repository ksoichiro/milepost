# fuda decision tasks: one flow for tasks whose goal is a decision

Date: 2026-12-13. Status: decided with the owner in the task, built the same day.

Extends the work kinds design (`2026-11-13-fuda-work-kinds-design.md`), the task
ask design (`2026-11-03-fuda-task-ask-design.md`), the open questions design
(`2026-10-29-fuda-open-questions-design.md`) and the undertakings design
(`2026-11-19-fuda-undertakings-design.md`). Those still apply unless this one
says otherwise.

## 1. Intent

Some tasks exist to decide something and record it, not to implement it. Before
this design the owner chose the entry each time (answer in Open questions, Ask,
or Start agent), the record took different forms (comment, or a file and a pull
request), and a later implementation task had to read both and reconcile them.

## 2. Decisions

1. **A work kind expresses "the goal is a decision".** A built-in preset
   `decision` (`model.WorkKindPresets`) has refine instructions (no
   implementation plan; Purpose, What is known, Options with a recommendation,
   What to decide) and agent instructions (change no files, commit nothing,
   open no pull request; compare, recommend, settle in conversation, then
   record). Refine picks it as a label when the project enables it. Ask and
   Start agent then follow the same instructions, so the owner does not choose
   an entry. Start agent on such a task starts a session that decides and
   records. It does not redirect to the Ask tab.
2. **Open questions can be settled by the agent.** The "Ask" button on a row
   still opens the Ask tab with the question filled in. The prompt now asks the
   agent to explain, compare the options and recommend one. Once the owner
   decides, the agent replaces the blank with `**label:** answer` using
   `update_task` (the replacement form of the open questions design 3.2).
   This reverses the non-goal "Answering open questions with the AI" of the task
   ask design. The agent never fills the blank before the owner decides.
3. **The record lives in fuda.** A decision is a task comment with its reason,
   a one-line summary, and the item moved to a done status. Nothing is written
   to the repository, because chats cannot edit files and a project may have no
   repository. The same rule is in the chat prompt (`chat_prompt.tmpl`) and the
   `decision` agent instructions.
4. **Decisions are collected by the implementation task.** After a decision the
   agent runs `search_tasks` for an existing task that must act on it (children,
   related and blocking tasks first) and comments on it and updates its body.
   Only when none exists does it create an implementation task in the project
   of the repository it changes, related to the decision item. The body states
   the decision as "Decision (source: title of the decision item)". When the
   decision changes a design document, the pull request of that implementation
   task updates it, as `AGENTS.md` already requires of any design change.

## 3. How the owner uses it

Once: in Preferences, Work kinds, add the `decision` preset, then check it in
the project's settings (`fuda project update --work-kinds decision`).

Each time:

1. Write the task as usual. When Refine reads it as a decision, it labels it
   `decision` and writes the body with options and a recommendation, leaving
   `**[TBD: ...]**` blanks for what only you can settle. Add the label yourself
   when Refine did not.
2. Open the task. Either press "Ask" on an Open questions row (the Ask tab
   opens with that question), or press Start agent. Both reach an agent that
   explains, compares options and recommends. It writes no code and opens no
   pull request.
3. Tell the agent your choice. For an Open questions row it replaces the blank
   with your answer. In every case it comments the decision with the reason,
   sets the summary and moves the item to a done status.
4. The agent then updates the existing implementation task that must act on the
   decision, or creates one. Start that task when you want the work built. Its
   pull request updates the design document when needed.

What it does not do: write files, commit, push, or fill a blank before you
decide. When done, read the summary on the task map: it is the list of decisions.

## 4. Not changed

- Chat rules 4 (no file edits) and the refusal while Refine is pending stay.
- The fuda workflow skill (`plugins/fuda/skills/fuda-workflow/SKILL.md`) is an
  agent instruction file and is changed in a separate task.
- Whether decision tasks are left out of auto start was decided later: they
  are (section 5).

## 5. Decision tasks are left out of auto start

A decision agent stops at its first question and waits for the owner, so an
automatic start at night only leaves a worktree and an In Progress task
behind, and "Your turn" piles up in the morning. The research it could do
first is not worth that, and the owner can start the task by hand when they
want it. The auto start design already accepts that a session waits for the
owner until morning, but it does not need to be started for a decision.

- A work kind has a flag `skip_auto_start` (`work_kinds.skip_auto_start`,
  migration `00068_work_kinds_skip_auto_start.sql`). The `decision` preset sets
  it, and the migration sets it on a `decision` kind that already exists.
- `Store.AutoStartCandidates` leaves out a todo task that has the label of a
  kind with the flag, when the task's project lists that kind in its
  `work_kinds`. A project that does not use the kind keeps the task, because the
  label means nothing there (work kinds design 2.2).
- The flag is a setting of the kind: a checkbox "Leave out of automatic starts"
  in Preferences, Work kinds, `milepost work-kind add|update --skip-auto-start`,
  and `skip_auto_start` in the work kinds API and in export and import.
- The Start agent button and bulk start are not affected: the owner picks the
  tasks there.
