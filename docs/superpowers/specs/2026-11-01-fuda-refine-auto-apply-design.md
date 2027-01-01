# fuda refine auto-apply and review pending

Status: draft, 2026-11-01. Refines the refine design
(`2026-10-25-fuda-refine-design.md`, 4.4), the refine pending design
(`2026-10-30-fuda-refine-pending-design.md`, 3 and 4.4) and the open
questions design (`2026-10-29-fuda-open-questions-design.md`, 3). This
document wins where they differ.

## 1. Intent

Apply keeps the text it replaces in an `Original text` block, so nothing
the owner wrote is lost. In practice the owner applies almost every
proposal and then fixes the result. The Apply click is a step with no
decision behind it.

So the server applies a successful proposal by itself. What the owner
still has to do is read the result and answer the blanks refine left.
Until they say they did, the task stays marked in the list the way a
proposal waiting for Apply is marked today.

## 2. Goals, non-goals, anti-goals

### Goals

- A refine run that succeeds is applied without a click, when nothing
  suggests the owner should decide first (3, "Auto-apply").
- A task whose applied proposal the owner has not reviewed carries
  the same list marker as a task with a proposal waiting for Apply.
- The owner ends the review with an explicit "Mark reviewed" action, in
  the Open questions box above the description. The action is not
  available while the description still has open questions.
- Proposals that are not auto-applied behave exactly as today (Apply,
  Dismiss, the edited-after-start confirm).
- Auto-apply can be turned off per project.
- The completion toast and notification say when refine was applied.

### Non-goals

- A filter or query term for review pending (`refine:pending` or
  similar), as in the refine pending design.
- Mark reviewed through the CLI or MCP tools. The HTTP endpoint exists,
  so they can be added later.
- Undoing an auto-apply. The original text is in the details block and
  the proposal stays in the timeline.
- A server-wide auto-apply switch. The setting is per project.
- Exporting the new `refinements` columns. The table is not exported
  (refine design 4.2).

### Anti-goals

- The server parsing blanks out of the body, or storing a "ready" flag
  derived from them (open questions design 2). The server only knows
  whether an auto-applied proposal was reviewed. Blanks are counted in
  the browser.
- Auto-applying over edits the owner made while the run was going, or
  over a proposal with an objection. Those need the owner's decision.
- The list marker and the detail disagreeing on what is pending
  (refine pending design 2).
- Changing the outcome of an existing database: proposals recorded
  before this change keep their current pending state.

## 3. Definitions

**Auto-apply.** When a refine run succeeds, the server applies the
proposal in the same transaction that records it, if all of these hold:

1. The task's project has `refine_auto_apply` on.
2. The proposal has no objection (after the manager drops objections
   for projects without a repository, as today).
3. The task's current title and body equal the refinement's
   `base_title` and `base_body` (the owner did not edit them while the
   run was going). A NULL body and an empty body count as equal, as in
   the web's edited check.

Otherwise the proposal is stored as today and waits for Apply or
Dismiss.

**Review pending.** The newest `succeeded` refinement of a task (by
`started_at`, then `id`) was applied, automatically or by hand, and has no
`reviewed_at`.

**Pending (`refine_pending`).** The newest `succeeded` refinement is
either waiting for Apply (not applied, not dismissed, as today) or
review pending. One boolean covers both, so the list marker shows for
either.

## 4. Decisions

### 4.1 Data

New migration `00013_refine_auto_apply.sql` (do not edit earlier ones).
Version 10 is the Go migration in `internal/store/migrate.go`, and 11 and
12 are SQL migrations from other features merged meanwhile:

- `refinements` gains `auto_applied INTEGER NOT NULL DEFAULT 0` and a
  nullable `reviewed_at TEXT`.
- `projects` gains `refine_auto_apply INTEGER NOT NULL DEFAULT 1`.
  Existing projects get auto-apply on, since that is now the normal
  behavior.

`model.Refinement` gains `AutoApplied bool` (`auto_applied`) and
`ReviewedAt *time.Time` (`reviewed_at`).

`model.Project` gains `RefineAutoApply bool` (`refine_auto_apply`).
`UpdateProjectInput` and `CreateProjectInput` gain an optional
`RefineAutoApply *bool`; omitted means unchanged on update and on (true)
at create.

The snapshot export includes `refine_auto_apply` on projects. A
snapshot without it (older exports) imports with auto-apply on.

`refine_pending` in `taskCols` becomes, for the newest succeeded
refinement: `dismissed_at IS NULL AND (applied_at IS NULL OR
reviewed_at IS NULL)`. A later change (migration `00049`) let a manual Apply
be reviewed too and set `reviewed_at = applied_at` on manually applied rows
that already existed, so they do not all turn pending at once.

### 4.2 Store

`SucceedRefinement` keeps its signature. After `finishRefinement`
records the proposal, in the same transaction, it checks 3
("Auto-apply") and, if it holds:

- Updates the task's title and body through the same path as
  `ApplyRefinement` (`appliedBody` keeps the current body in the
  `Original text` block), with actor `model.RefineActor`
  (`claude-code`). The title and body activities and `task.updated`
  carry that actor.
- Sets `applied_at`, `auto_applied = 1` and `updated_at` on the
  refinement.
- Appends activity `refine` with new value `applied`, actor
  `claude-code`, and writes event `refinement.applied`, after
  `refinement.succeeded`.

The shared part of `ApplyRefinement` and auto-apply is factored into one
helper so both write the same body. Doing it in one transaction means
an owner edit cannot land between the check and the write.

`Store.ReviewRefinement(ctx, actor, id, rid) (*model.Task, error)`,
shaped like `DismissRefinement`:

- Not found, or the refinement belongs to another task: `ErrNotFound`.
- Not applied (`applied_at` is null), or `reviewed_at` already set:
  `ErrConflict`. A manual Apply can be reviewed too: it may leave blanks, so
  the owner still ends it with Mark reviewed.
- Sets `reviewed_at` and `updated_at` on the refinement.
- Appends activity `refine` with new value `reviewed`, with the caller's
  actor, and writes event `refinement.reviewed`.
- Does not change the task's title or body. It leaves `updated_at` alone too,
  except for the move below.
- When the project's `refine_review_to_todo` is on (default) and the task's
  status category is `backlog`, moves the task to the project's first `todo`
  status (lowest rank) through `updateTaskTx`, in the same transaction and with
  the caller's actor, so activity and `task.updated` follow as for any status
  change and `updated_at` moves. Other categories stay put, and a project
  without a `todo` status only records the review. The store still does not
  look at blanks: the web UI enables Mark reviewed only when none are left,
  and that click is the trigger. Apply itself, manual or automatic, does not
  move the task, since blanks may remain in the applied body.
- Returns the task.

It does not require the refinement to be the newest. Reviewing an older
one is harmless and avoids a race with a run that just finished.

The store does not look at blanks. The rule "not while open questions
remain" is enforced by the web UI only (anti-goals).

### 4.3 API

`POST /api/v1/tasks/{id}/refinements/{rid}/review`, operation ID
`review-refinement`, same input as apply and dismiss, returns the task.
404 and 409 follow 4.2. Like apply and dismiss, it answers 503 when
refine is not configured.

The project endpoints accept and return `refine_auto_apply`. OpenAPI
and the generated TypeScript types are regenerated.

### 4.4 Web UI

**Open questions box (review).** The box above the description also
shows while the task is review pending (3), even with no blanks. It
finds the refinement from the task detail: the newest succeeded
refinement, applied (automatically or by hand), without `reviewed_at`.

- With blanks: as today ("Open questions (n)", the rows), plus a
  disabled **Mark reviewed** button and a hint that it becomes
  available once every question is answered.
- Without blanks (none left, or none from the start): title
  "Refine applied", hint "Read the refined description, then mark it
  reviewed." (or "All open questions are answered." when the last one
  was answered here), and an enabled **Mark reviewed** button.
- Questions to ask during the work (open questions design 3.5) are not blanks
  in this sense: they have their own box below and never disable
  **Mark reviewed**.
- Blanks are counted on the text being edited, the same text the rows
  use, so the button follows answers before autosave.
- Mark reviewed is disabled while the body has unsaved changes or a
  save is in flight, so "reviewed" never refers to text the server does
  not have yet. (Designer's call.)
- Mark reviewed calls the review endpoint and then invalidates the task
  and the task lists, like Apply and Dismiss. On success the box goes
  away (or shows only the blanks, which cannot happen since the button
  required none).
- When the task is not review pending, the box behaves exactly as
  today.

**Proposal card.** An auto-applied proposal folds like an applied one,
labeled "Refine proposal (auto-applied)", with its button reading
"Applied". It shows no Dismiss. Proposals that were not auto-applied
keep today's card, Apply, Dismiss and the edited-after-start confirm.

**Task row.** The marker is unchanged in shape and place. Its tooltip
and accessible name become "Refine waiting for review", which fits
both a proposal waiting for Apply and an auto-applied one waiting for
review. (Designer's call: one field, one label.)

**Activity.** The `refine` row renders `applied` by `claude-code` as
"claude-code applied a refine proposal" (unchanged wording, the actor
tells it was automatic) and `reviewed` as
"<actor> reviewed a refine proposal".

**Toast and notification.** When the newest refinement of a finished
run succeeded and is auto-applied, the text is
"<ID> refined and applied". A succeeded run that was not applied keeps
"<ID> refined"; a failed one keeps "<ID> refine failed".

**Project settings.** The project section in Preferences gains a
checkbox "Apply refine proposals automatically", saved like the other
project fields. Its help text says that proposals with an objection or
over edits made during the run still wait for Apply.

## 5. Known limits

- If the owner has unsaved edits in the description while auto-apply
  writes the body, the detail keeps the draft (`TaskBody` only replaces
  text when there is no unsaved edit), and autosave then overwrites the
  applied body. The proposal stays in the timeline, and the task stays
  review pending. This is the same behavior as any agent writing the
  body while the owner types; it is not special-cased here.

## 6. Left to the builder

- Exact SQL shape for the new `refine_pending` expression, within 4.1.
- Test placement, following the existing store, server and web tests.
- CSS of the box in its "Refine applied" form, reusing the Open
  questions styles.
- Whether `Project` JSON in CLI output prints the new field (it does if
  the CLI prints the whole object).
