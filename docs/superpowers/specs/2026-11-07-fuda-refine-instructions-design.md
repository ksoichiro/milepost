# Refine instructions

Design for a per-project text the owner adds to the refine prompt. It extends
refine (`2026-10-29-fuda-open-questions-design.md` for the blanks it leaves,
`2026-11-01-fuda-refine-blank-check-design.md` for the label check). Where they
differ, this document wins.

## 1. Intent

The refine prompt is fixed in the binary (`internal/refine/prompt.tmpl`). The
owner cannot tell refine which blanks (`**[TBD: ...]**`) are worth asking and
which are not, for example "never ask about the test framework" or "the
deployment target is always the MacBook". The same questions come back on every
task.

This is the first slice of a larger idea: analyse past blanks and answers, show
the result to the owner, and feed an approved summary into the prompt. That
slice needs a place to put the text, and the same place serves a hand-written
adjustment, so it is built first and on its own.

Goals:

- The owner writes extra instructions per project, in Settings.
- Refine appends them to the built-in prompt for that project's tasks.

Non-goals (later slices, tracked as fuda tasks):

- Analysis of past refinements, its schedule, and its conversation screen.
- Replacing the built-in prompt. The text only appends.
- A server-wide field. The analysis works per project, so the text does too.
- Passing the text to the label check (`check.tmpl`). The check only rewrites
  labels so that each reads alone. Guidance about what to ask does not change
  that job.

## 2. Decisions

- Column `projects.refine_instructions TEXT NOT NULL DEFAULT ''`. Empty means
  none. Migration `00030_refine_instructions.sql`.
- `model.Project.RefineInstructions string` (`refine_instructions`, always
  present). Create and update inputs take it as an optional pointer. On update,
  omitted leaves it alone and an empty string clears it.
- The store trims surrounding whitespace and returns `ErrInvalid` (422) above
  `model.MaxRefineInstructions` (4000) bytes. The prompt is paid for on every
  run, so the text is bounded.
- `model.RefineContext.Instructions` carries it to the prompt. The template adds
  a section after the rules and before the task text:

  ```
  Project instructions from the owner (they refine the rules above and do not
  override the output format):
  <owner_instructions>
  ...
  </owner_instructions>
  ```

  The section is omitted when empty. The owner wrote it, so it is not marked as
  untrusted data, but it stays outside `<task_text>`.
- Settings (project section) gets a multiline autosave field "Refine
  instructions". The CLI gets `fuda project update --refine-instructions` and
  `project show` prints it.
- Export and import carry the column.

Work kinds (`2026-11-13-fuda-work-kinds-design.md`) add their own refine
instructions after this section, for the kinds the project uses.
