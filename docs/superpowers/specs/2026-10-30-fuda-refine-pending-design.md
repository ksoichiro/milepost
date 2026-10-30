# fuda refine pending: list marker and dismiss

Status: approved in conversation on 2026-10-30. Refines the refine design
(`2026-10-25-fuda-refine-design.md`, 4.2, 4.5 and 4.7), which wins where
this document is silent.

## 1. Intent

When a refine run finishes, the owner gets a toast or a browser
notification, but the task list shows nothing. A proposal waiting for a
decision is only visible after opening the task. The owner also has no
way to say "I read this and will not apply it": the proposal stays open
in the detail and keeps looking like unfinished work.

This adds a marker on task list rows that have a proposal waiting, and a
Dismiss action next to Apply that closes a proposal without applying it.

## 2. Goals, non-goals, anti-goals

### Goals

- A task with a pending proposal is recognizable in the task list
  without opening it.
- Applying or dismissing the proposal removes the marker.
- A dismissed proposal stays in the detail timeline as history, folded
  like applied and superseded ones.
- The existing completion toast and browser notification keep working
  unchanged.

### Non-goals

- A filter or query term for pending proposals (`refine:pending` or
  similar). Can be added later if the marker is not enough.
- Dismissing from the running indicator, the toast, or the notification.
  Dismiss happens in the task detail only, after reading the proposal.
- Undoing a dismiss. A dismissed proposal is still readable in the
  timeline, and refine can be run again.
- Dismiss through the CLI or MCP tools. The HTTP endpoint exists, so
  they can be added later.
- Exporting `dismissed_at`. The `refinements` table is not exported
  (refine design 4.2).

### Anti-goals

- A marker that stays after Apply or Dismiss, or that appears for a
  proposal the detail does not offer to apply. The list and the detail
  must agree on what "pending" means.
- Widening the task row or pushing other chips out on a phone.

## 3. Definitions

**Pending proposal.** A task has a pending proposal when its newest
`succeeded` refinement (by `started_at`) has neither `applied_at` nor
`dismissed_at` set. This is the rule `RefineCard` already uses for the
open card (latest succeeded, not applied, not superseded), extended with
dismissed. A later `running` or `failed` run does not hide it, the same
as in the detail today.

## 4. Decisions

### 4.1 Data

New migration `00004_refine_dismiss.sql` (do not edit earlier ones):
`refinements` gains a nullable `dismissed_at TEXT`.

`model.Refinement` gains `DismissedAt *time.Time` (`dismissed_at`).

`model.Task` gains `RefinePending bool` (`refine_pending`). It is
computed in SQL as part of `taskCols`, so every task payload (list,
search, detail, the task returned by update endpoints) carries it. It is
not stored and not accepted as input.

### 4.2 Store

`Store.DismissRefinement(ctx, actor, id, rid) (*model.Task, error)`,
mirroring `ApplyRefinement`:

- Not found, or the refinement belongs to another task: `ErrNotFound`.
- State is not `succeeded`, or `applied_at` or `dismissed_at` is set:
  `ErrConflict`.
- Sets `dismissed_at` and `updated_at` on the refinement.
- Appends activity `refine` with new value `dismissed`, with the caller's
  actor.
- Writes event `refinement.dismissed`.
- Returns the task, now with `refine_pending` false.

`ApplyRefinement` also returns `ErrConflict` for a dismissed proposal.
Dismissed is final like applied.

Dismiss does not change the task's title, body or `updated_at`.
(Designer's call: the task itself did not change.)

### 4.3 API

`POST /api/v1/tasks/{id}/refinements/{rid}/dismiss`, operation ID
`dismiss-refinement`, same input as apply, returns the task. 404 and 409
follow 4.2. Like apply, it answers 503 when refine is not configured.
OpenAPI and the generated TypeScript types are regenerated.

### 4.4 Web UI

**Task row.** When `refine_pending` is true, the row shows a lucide
`Sparkles` icon (the icon of the running indicator) at the end of the
title column, before the parent and the chips, so markers line up across
rows. It is in the accent color, with the tooltip and accessible name
"Refine proposal waiting". It is not a button. On the stacked phone
layout it stays next to the title. It takes no space when absent.

**Proposal card.** The open proposal card gets a **Dismiss** button next
to Apply. Dismiss does not ask for confirmation (designer's call: the
proposal stays readable in the timeline, and refine can run again).
Both buttons are disabled while either request is pending. A dismissed
proposal folds to "Refine proposal (dismissed)", with its Apply button
disabled and labeled "Dismissed". Folded cards (applied, superseded,
dismissed) show no Dismiss button.

**Activity.** The `refine` row with `dismissed` renders as
"<actor> dismissed a refine proposal" in the web UI. The CLI and MCP
renderers print activity fields generically, so they need no change.

**Freshness.** Dismiss and Apply invalidate the task and the task lists,
as Apply does today. When a run disappears from the refine status (it
finished), the task lists are invalidated too, so the marker appears
without waiting for the 30 second list refresh. This happens whether or
not the run raises a toast.

## 5. Left to the builder

- The exact SQL for `refine_pending` (correlated subquery or `EXISTS`),
  as long as it follows section 3 and the list query stays fast for a
  personal-sized database.
- CSS details of the marker, within the anti-goals.
- Test placement, following the existing store, server and web tests.
