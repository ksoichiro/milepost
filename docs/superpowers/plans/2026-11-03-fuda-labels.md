# Labels Implementation Plan

Spec: `docs/superpowers/specs/2026-11-03-fuda-labels-design.md`. Tests first,
one commit per task.

## Task 1: Backend (done)

- [x] Migration `00024_labels.sql`, `internal/store/label.go` (CRUD, summaries,
  set on task, delete detaches with activity), `label:` filter in
  `internal/query` and `buildWhere`, `labels` on tasks (list, detail, create,
  update), export and import, REST endpoints in `internal/server/api_label.go`,
  OpenAPI regenerated.
- Tests: `internal/store/label_test.go`, `internal/server/api_label_test.go`,
  `internal/query/query_test.go`, export round trip in `data_test.go`.

## Task 2: Web data layer

- [x] `useLookups` also returns `labels` (summaries) from
  `GET /api/v1/projects/{prefix}/labels`, key `queryKeys.labels(prefix)`.
- [x] `useCreateLabel`, `useUpdateLabel`, `useDeleteLabel` next to the
  milestone mutations. Deleting or renaming a label also invalidates the task
  list and task detail queries, because the labels are denormalized into rows.
- [x] Task patch `labels: string[]` works through the optimistic task update:
  the cached rows get `labels` rebuilt from the label lookup.
- [x] MSW handlers in `web/src/test/handlers.ts` for the new endpoints.

## Task 3: Chips and the filter link

- [x] `LabelChip` component (colored dot or tint from `color`, default when
  empty, readable in light and dark). Used in `TaskRow` after the title and in
  the task detail.
- [x] Clicking a chip navigates to the task list with `label:<name>` (quoted
  when it has spaces) in the search, replacing a previous `label:` term.

## Task 4: Task detail label picker

- [x] A Labels field in `TaskSelectors` opens a popover (same pattern as
  `FieldPopover`) listing the project's labels with checkmarks, a text input
  that filters them, and a "Create <text>" row on Enter when no label has that
  name. Creating calls `useCreateLabel` then patches the task's `labels`.
- [x] Keyboard: `l` opens the picker, listed in `ShortcutOverlay`.

## Task 5: Labels page

- [x] Route `/p/$prefix/labels` and a Rail entry after Milestones, with the
  phone layout following Milestones.
- [x] `LabelsScreen`: list with name, description, color swatch, open and done
  counts. Rows link to the filtered task list. Inline rename, color choice
  (a fixed palette plus a hex input), description edit, delete with confirm
  text saying the label is removed from its tasks.
- [x] Add Labels to the command palette (go to Labels).

## Task 6: Verify

- [x] `make ci`, `make web-e2e`, one Playwright flow: create a label from the
  picker, see the chip, open the Labels page, click through to the filtered
  list, delete the label.
