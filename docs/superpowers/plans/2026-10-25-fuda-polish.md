# fuda polish (slice 3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship roadmap slice 3 of fuda: drag and drop reordering in every list of the web UI (tasks across and within groups, milestones, statuses, task types) and `fuda data export --format markdown`.

**Architecture:** Two independent halves. Server side, `PATCH /api/v1/tasks/{id}` learns the three position fields of `MoveInput` so a cross-group drop is one transaction; the move helpers in `internal/store/move.go` are shared, not duplicated. Web side, `@dnd-kit/core` drives pointer drags; all decisions about what a drop means are pure functions (`planDrop`, `sideOf`, `planReorder`) that are unit tested, and the React wiring is tested by stubbing `DndContext` and firing its drag events. Markdown export is a pure rendering package over `model.Snapshot` plus a thin cobra command; the server does not change.

**Tech Stack:** Go 1.26 and the slice 1 stack; the slice 2 web stack and pins (see `docs/superpowers/plans/2026-10-24-fuda-web.md` header). New: `@dnd-kit/core` 6.3.1 (brings `@dnd-kit/accessibility`, `@dnd-kit/utilities`, `tslib`). No other new dependency; the YAML front matter is written by hand.

**Spec:** `docs/superpowers/specs/2026-10-25-fuda-polish-design.md` (all sections). It refines `docs/superpowers/specs/2026-10-24-fuda-design.md` 4.4, 4.11 and 5, and `docs/superpowers/specs/2026-10-24-fuda-web-design.md` 4.3, 4.5, 4.6.

## Global Constraints

- Only `fuda server run` opens the database. Markdown export renders in the CLI from `GET /api/v1/data/export`.
- Server layering as in slice 2: rules in `internal/store` inside `withTx`; handlers map errors (`ErrNotFound` 404, `ErrConflict` 409, `ErrInvalid` 422). Regenerate `web/openapi.json` and `web/src/api/schema.d.ts` with `make openapi` after any input struct change; `make ci` runs `openapi-check`.
- Drag is enabled only when `window.matchMedia("(pointer: fine)").matches` is true. No `matchMedia` (jsdom without the stub) means no drag. The keyboard moves and buttons from slice 2 stay untouched.
- Pointer sensor activation distance 6 px. dnd-kit keyboard sensor off. Escape and a drop outside every target cancel.
- Drop targets for a task: rows whose finished state (`isFinished`) equals the dragged task's, and every group header. Nothing else.
- One request per drop: same group between rows → `POST .../move`; other group between rows → `PATCH` with field and `before`/`after`; group header of another group → `PATCH` with the field only, plus `before` the first same-state row of that group when it has one.
- Group field per mode: `priority` → `priority` or `clear_priority: true`; `status` → `status` (name); `milestone` → `milestone` (name) or `clear_milestone: true`.
- Optimistic update on every drop; on error revert to server state and toast the problem detail (existing `useTaskWrite` behavior).
- Markdown export layout: `DIR/<PREFIX>/README.md`, `DIR/<PREFIX>/<PREFIX>-<n>.md`; front matter keys in this order: `id, project, title, type, status, status_category, priority, milestone, parent, children, related, created_at, updated_at, completed_at`; every string double quoted with `strconv.Quote`-style escaping; nullable scalars written as `null`; `children` and `related` always present (`[]` when empty), sorted by display ID number; timestamps RFC 3339 UTC (`time.RFC3339Nano` is not used; `2006-01-02T15:04:05Z07:00` after `.UTC()`); comments as `### <actor>, <created_at>`; files 0600, directories 0700; overwrite, never delete.
- Bundle budget: `make web-size` total at most 256000 bytes gzipped.
- English identifiers, comments, UI copy, and commits (Conventional Commits, scopes `store`, `server`, `cli`, `export`, `web`, `docs`). Files end with a newline.

## Review Focus

1. A drop whose `PATCH` the server rejects (409 compare-and-set, 422 unknown status): the row must snap back to its old group and position and a toast must appear, not a half-applied state (Task 6, `TaskList.dnd.test.tsx` `rejectedDropRevertsAndToasts`).
2. `UpdateTask` with an invalid field and a valid position: neither the field nor the rank may change (Task 1, `TestUpdateTaskInvalidFieldLeavesRankUnchanged`).
3. Titles containing `"`, `\`, `:` or newlines, and bodies starting with `---`: the task file must stay valid YAML plus Markdown (Task 3, `TestFrontMatterQuotesEveryString`, `TestBodyStartingWithFrontMatterDelimiter`).
4. A task dragged onto itself or onto its own neighbor on the side it already occupies: no request is sent (Task 5, `planDrop.test.ts` `sameSpotIsNoop`).
5. A coarse pointer (phone) or a browser without `matchMedia`: rows carry no drag attributes and every slice 2 test still passes unchanged (Task 6, `coarsePointerDisablesDrag`).

---

## File structure

Server (Go):

- `internal/model/input.go`: `UpdateTaskInput` gains `After`, `Before`, `Position`.
- `internal/store/move.go`: factor `resolveTaskAnchor` and `applyTaskMove` out of `MoveTask`; `UpdateTask` calls them.
- `internal/store/task.go`: `UpdateTask` handles the position fields.
- `internal/export/markdown/` (new): `render.go` (snapshot → files), `yaml.go` (front matter emitter), tests.
- `internal/cli/data.go`: `--format markdown`, `--project`.
- `README.md`, `deploy/README.md`: Markdown export documentation.

Web:

- `web/src/lib/pointer.ts`: `finePointer()`.
- `web/src/features/tasks/dropPlan.ts`: `DropTarget`, `DropRequest`, `planDrop`, `sideOf`.
- `web/src/components/dnd/ReorderList.tsx`: `ReorderList`, `useReorderRow`, `planReorder`, `dragSensors`.
- `web/src/features/tasks/TaskList.tsx`, `TaskRow.tsx`, `GroupHeader.tsx`, `TaskListPage.tsx`: task drag wiring.
- `web/src/features/milestones/MilestonesScreen.tsx`, `MilestoneRow.tsx`, `web/src/features/settings/RankedList.tsx`: handle drag.
- `web/src/api/mutations.tasks.ts`: optimistic update for a patch that carries a position.
- `web/src/test/dnd.ts`: `mockDndKit()` stub; `web/src/test/viewport.ts`: answers `(pointer: fine)`.
- `web/e2e/dnd.spec.ts`: one real drag.

Docs: amendments listed in spec 4.6.

---

### Task 1: Store: `UpdateTask` accepts a position

**Files:**
- Modify: `internal/model/input.go:35-48`
- Modify: `internal/store/move.go:105-155`, `internal/store/task.go:396-525`
- Test: `internal/store/task_test.go`

**Interfaces:**
- Produces: `model.UpdateTaskInput{After, Before, Position *string}` (json `after`, `before`, `position`, all `omitempty`); `func resolveTaskAnchor(tx *sql.Tx, t *model.Task, target moveTarget) (anchorID string, err error)`; `func applyTaskMove(tx *sql.Tx, actor string, t *model.Task, target moveTarget) error` (writes rank and `updated_at`, appends `task.moved`). `MoveTask` is rewritten on top of them with identical behavior.

- [x] **Step 1: Write failing tests** in `task_test.go`, using `seedTasks`, `taskOrder`, `assertOrder` from `move_test.go`:
  - `TestUpdateTaskWithBeforeMovesAndChangesField`: 3 tasks; update `MOD-3` with `Priority: ptr("P0"), Before: ptr("MOD-1")`; order `MOD-3, MOD-1, MOD-2`; priority `P0`; events of type `task.updated` and `task.moved` both exist for the task, in that order by `at`/rowid.
  - `TestUpdateTaskPositionOnlyMoves`: update `MOD-1` with only `Position: ptr("bottom")`; order `MOD-2, MOD-3, MOD-1`; `updated_at` advanced; no `task.updated` event, one `task.moved`.
  - `TestUpdateTaskMoveValidation`: table of `ErrInvalid` cases: two anchors; `Before` = self; `Position: ptr("middle")`; `After` pointing at a task in another project.
  - `TestUpdateTaskInvalidFieldLeavesRankUnchanged`: `Status: ptr("Nope"), Before: ptr("MOD-1")` on `MOD-3` → `ErrInvalid` and `taskRanks` unchanged.
  - `TestUpdateTaskConflictWithMoveLeavesRank`: stale `ExpectedUpdatedAt` plus `Position: top` → `ErrConflict`, ranks unchanged.
- [x] **Step 2: Run** `go test ./internal/store -run 'TestUpdateTask(WithBefore|PositionOnly|MoveValidation|InvalidField|ConflictWithMove)' -v`; expect compile failure on the new fields.
- [x] **Step 3: Implement.** Add the fields. In `move.go`, extract `resolveTaskAnchor` and `applyTaskMove` from `MoveTask`. In `UpdateTask`: before the transaction, when any position field is set, `parseMove(model.MoveInput{...})`; inside, keep the field logic as is, replace the `len(changes) == 0` early return with `len(changes) == 0 && !hasMove`, run the field `UPDATE`/activity/`task.updated` only when `len(changes) > 0`, then `applyTaskMove` when `hasMove`, then `upsertFTS` and reload.
- [x] **Step 4: Run** `go test -race ./internal/store` and `golangci-lint run ./internal/...`; expect PASS, and the existing `TestMoveTask*` still green.
- [x] **Step 5: Commit** `feat(store): let UpdateTask reposition the task in the same transaction`.

### Task 2: Server and client: position through `PATCH`

**Files:**
- Modify: `internal/server/api_task.go` (doc string of `update-task` only, if any), `web/openapi.json`, `web/src/api/schema.d.ts` (generated)
- Test: `internal/server/api_task_test.go`

**Interfaces:**
- Consumes: Task 1 fields. `client.UpdateTask` already sends `UpdateTaskInput`.
- Produces: `components["schemas"]["UpdateTaskInput"]` with optional `after`, `before`, `position` in `schema.d.ts`.

- [x] **Step 1: Write failing tests** in `api_task_test.go` with the client, like `TestMoveTaskAfter`: `TestPatchWithBeforeMovesAndChangesPriority` (three tasks; patch C with priority P0 and before A; returned `Rank < A.Rank`, `Priority == "P0"`); `TestPatchTwoAnchorsIs422`.
- [x] **Step 2: Run** `go test ./internal/server -run 'TestPatch(WithBefore|TwoAnchors)' -v` with Task 1 temporarily stashed or on the commit before it; expect failure (Huma rejects the unknown properties with 422, or the rank is unchanged). With Task 1 in place both should pass; if the two-anchor case is not 422, check `mapErr`.
- [x] **Step 3: Regenerate.** Run `make openapi` to regenerate `web/openapi.json` and `schema.d.ts`; confirm `UpdateTaskInput` lists the three properties.
- [x] **Step 4: Run** `make ci`; expect green including `openapi-check`.
- [x] **Step 5: Commit** `feat(server): accept before, after and position in PATCH /tasks/{id}`.

### Task 3: Markdown rendering package

**Files:**
- Create: `internal/export/markdown/render.go`, `internal/export/markdown/yaml.go`
- Test: `internal/export/markdown/render_test.go`, `yaml_test.go`

**Interfaces:**
- Produces:
  ```go
  // File is one output file, Path relative to the export root with forward slashes.
  type File struct { Path string; Content []byte }
  // Render lays out the snapshot. prefixes nil means every project; otherwise
  // only the listed prefixes (case-insensitive). Unknown prefixes are an error.
  func Render(snap *model.Snapshot, prefixes []string) ([]File, error)
  // TaskCount is the number of task files in files (README.md files excluded).
  func TaskCount(files []File) int
  ```
  Internal: `func frontMatter(pairs []kv) string` where `kv{key string; value any}` and `value` is `string`, `*string`, `[]string`, `nil`; strings are quoted with `strconv.Quote`-style escaping (write `quoteYAML(s string) string`).

- [x] **Step 1: Write failing tests** with a hand-built `model.Snapshot` (two projects `MOD` and `WEB`; `MOD` has a parent `MOD-1` with child `MOD-2`, `MOD-2` related to `WEB-1`, one comment on `MOD-2`, `MOD-1` with nil body and nil priority):
  - `TestRenderLayout`: paths are exactly `MOD/README.md, MOD/MOD-1.md, MOD/MOD-2.md, WEB/README.md, WEB/WEB-1.md` (sorted).
  - `TestTaskFileFrontMatterAndBody`: `MOD/MOD-2.md` begins with `---\nid: "MOD-2"\nproject: "MOD"\ntitle: ...` through `completed_at: null\n---\n\n# <title>\n\n<body>\n\n## Comments\n\n### claude-code, 2026-10-24T09:12:33Z\n\n<comment>\n`; `children: []`, `related: ["WEB-1"]`, `parent: "MOD-1"`.
  - `TestNilBodyAndNoComments`: `MOD/MOD-1.md` ends right after the `# title` line (plus one newline), no `## Comments`, `priority: null`, `children: ["MOD-2"]`.
  - `TestFrontMatterQuotesEveryString`: title `He said "hi": \ ok` renders as `title: "He said \"hi\": \\ ok"`; a title with a newline is escaped as `\n`.
  - `TestBodyStartingWithFrontMatterDelimiter`: body `---\nnot front matter` is written verbatim after the `# title` blank line; the file still has exactly one front matter block (first line `---`, closing `---` before `# `).
  - `TestReadmeListsTasksInRankOrder`: `MOD/README.md` has `# <name>`, description, `## Statuses` (`- Backlog (backlog)` lines), `## Task types`, `## Milestones` (`- v0.3 (2026-11-01)` or `(no date)`), `## Tasks` table rows `| [MOD-2](MOD-2.md) | Todo | P1 | title |` ordered by rank; a `|` in a title is written as `\|`.
  - `TestRenderFiltersPrefixes`: `prefixes = ["mod"]` yields only `MOD/*`; `MOD-2` still has `related: ["WEB-1"]`; `["NOPE"]` returns an error mentioning `NOPE`.
  - `TestTaskCount` counts 3 for the full render.
- [x] **Step 2: Run** `go test ./internal/export/markdown -v`; expect compile failure.
- [x] **Step 3: Implement** `yaml.go` (`quoteYAML`, `frontMatter`) and `render.go` (`Render`, `TaskCount`, unexported `renderTask`, `renderReadme`). Children come from `ParentID` equality across the project's tasks; related from `snap.Relations` where either end is the task, mapped to display IDs through an ID→display-ID index built over all projects (so cross-project IDs resolve even when filtered out).
- [x] **Step 4: Run** `go test -race ./internal/export/... && golangci-lint run ./internal/export/...`; expect PASS.
- [x] **Step 5: Commit** `feat(export): render a snapshot as a Markdown tree`.

### Task 4: CLI: `--format markdown` and `--project`

**Files:**
- Modify: `internal/cli/data.go:19-59`, `README.md` ("Quickstart" or a new "Export" paragraph after it), `deploy/README.md` (next to the nightly backup section)
- Test: `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: `markdown.Render`, `markdown.TaskCount`.

- [x] **Step 1: Write failing tests** in `cli_test.go` (new `TestDataExportMarkdown`): create `MOD` with two tasks and `WEB` with one; `data export --format markdown --out DIR` creates `DIR/MOD/README.md`, `DIR/MOD/MOD-1.md`, `DIR/MOD/MOD-2.md`, `DIR/WEB/WEB-1.md`; stdout is `exported 3 tasks to DIR`; `--json` prints `{"exported": DIR, "tasks": 3}`; `--project mod` writes only `MOD/`; `--project NOPE` fails; `--format markdown --out -` fails mentioning a directory; a pre-existing `DIR/MOD/stale.md` survives a second export; file mode is `0600`. Update the existing assertion that `--format md` fails: it now fails with `unsupported format "md"` (accepted values `json`, `markdown`).
- [x] **Step 2: Run** `go test ./internal/cli -run TestDataExportMarkdown -v`; expect failure on the unsupported-format error.
- [x] **Step 3: Implement** in `newDataExportCmd`: `--format json|markdown`, `--project` (`StringArrayVar`, repeatable, only valid with `markdown`: error otherwise), write files with `os.MkdirAll(dir, 0o700)` and `os.WriteFile(path, content, 0o600)`.
- [x] **Step 4: Document**: in `README.md` add a short "Export" paragraph with the two commands (`--format json --out fuda.json`, `--format markdown --out ./export/`, `--project`); in `deploy/README.md` one sentence that a nightly Markdown export can be added to the backup plist's command if wanted.
- [x] **Step 5: Run** `make ci`; expect green.
- [x] **Step 6: Commit** `feat(cli): add Markdown export with a per-project filter`.

### Task 5: Web: drop planning, pointer gate, dependency, test stub

**Files:**
- Modify: `web/package.json` (add `"@dnd-kit/core": "6.3.1"` to dependencies; `pnpm install` updates the lockfile)
- Create: `web/src/lib/pointer.ts`, `web/src/features/tasks/dropPlan.ts`, `web/src/components/dnd/ReorderList.tsx` (pure parts only in this task: `planReorder`, `dragSensors`), `web/src/test/dnd.ts`
- Modify: `web/src/test/viewport.ts` (`matches()` answers `(pointer: fine)` with `true` while a viewport is mocked and the width is at least 768, `false` below; `(pointer: coarse)` the inverse)
- Modify: `web/src/api/mutations.tasks.ts:198-220`
- Test: `web/src/features/tasks/dropPlan.test.ts`, `web/src/components/dnd/ReorderList.test.ts`, `web/src/api/mutations.test.tsx`

**Interfaces:**
- Produces:
  ```ts
  // lib/pointer.ts
  export function finePointer(): boolean; // matchMedia("(pointer: fine)").matches, false without matchMedia
  // features/tasks/dropPlan.ts
  export type Side = "before" | "after";
  export type DropTarget = { kind: "row"; taskId: string; side: Side } | { kind: "group"; groupKey: string };
  export type DropRequest =
    | { kind: "move"; id: string; move: MoveInput }
    | { kind: "patch"; id: string; patch: UpdateTaskInput }
    | null;
  export function sideOf(activeRect: { top: number; height: number }, overRect: { top: number; height: number }): Side;
  // draggedId and DropTarget.taskId are Task.id (ULID); the returned id is the display_id the mutations take.
  export function planDrop(groups: Group[], draggedId: string, target: DropTarget): DropRequest;
  export function groupPatch(group: Group): UpdateTaskInput; // from Group.field, with the clear_* rule
  // components/dnd/ReorderList.tsx (pure)
  export function planReorder(activeId: string, overId: string, side: Side): MoveInput | null; // null when same id
  export function dragSensors(): ReturnType<typeof useSensors>; // PointerSensor, distance 6
  // test/dnd.ts
  export function mockDndKit(): { start(activeId: string): void; end(activeId: string, overId: string | null, rects?: {active: Rect; over: Rect}): void; cancel(): void };
  ```
  `mockDndKit` uses `vi.mock("@dnd-kit/core")` so `DndContext` renders its children and records the latest `onDragStart`/`onDragEnd`/`onDragCancel`/`onDragOver`; `useDraggable`/`useDroppable` return inert refs with `isDragging`/`isOver` false and expose `attributes` with `data-draggable="true"`; `DragOverlay` renders nothing. `end()` builds `{ active: { id, rect: { current: { translated: rects.active } } }, over: { id, rect: rects.over } }`.

- [x] **Step 1: Write failing tests.**
  - `dropPlan.test.ts` with groups built from `groupTasks` over copies of the msw fixture tasks (`MOD-1` P0 In Progress, `MOD-2` P2 Todo, `MOD-3` none Backlog, `MOD-4` P1 Done), with `MOD-3` set to `P2` as `TaskList.mutations.test.tsx` does so P2 has two rows (MOD-2 then MOD-3 by rank): `sideOfPicksBeforeAboveCenter`; `sameGroupRowSendsMove` (MOD-3 before MOD-2 → `{kind:"move", id:"MOD-3", move:{before:"MOD-2"}}`); `sameSpotIsNoop` (MOD-2 after MOD-2, and MOD-2 before MOD-3, which it already precedes → `null`); `otherGroupRowSendsPatchWithPosition` (MOD-2 before MOD-1 in priority mode → `{kind:"patch", patch:{priority:"P0", before:"MOD-1"}}`); `noPriorityGroupClears` (→ `clear_priority: true`); `statusModeSendsStatusName`; `milestoneModeSendsNameOrClear`; `headerOfOtherGroupSendsFieldOnly` when that group is empty; `headerOfGroupWithRowsSendsBeforeFirstSameStateRow`; `headerOfOwnGroupIsNoop`; `differentFinishedStateRowIsNoop` (open MOD-2 onto finished MOD-4 → `null`).
  - `ReorderList.test.ts`: `planReorderBeforeAndAfter`, `planReorderSelfIsNull`.
  - `mutations.test.tsx`: `patchWithBeforePlacesRowOptimistically` (existing style of the file: mutate, read the cached list before the held write resolves; the task carries the new priority and a rank between its new neighbors).
- [x] **Step 2: Run** `pnpm --dir web test -- dropPlan ReorderList mutations`; expect failures on missing modules.
- [x] **Step 3: Implement.** `pnpm --dir web add @dnd-kit/core@6.3.1`. Write `pointer.ts`, `dropPlan.ts`, the pure half of `ReorderList.tsx`, `test/dnd.ts`, extend `viewport.ts`. In `useUpdateTask.optimisticList`, after `changesFor`, call `moved(tasks, id, { before, after, position })` when any is set (reuse the existing `moved`; it already sorts by rank).
- [x] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`; expect green. Run `make web-size` and record the total in this task's commit message body; stop if it exceeds 256000.
- [x] **Step 5: Commit** `feat(web): add drop planning and the dnd-kit dependency`.

### Task 6: Web: drag tasks in the list

**Files:**
- Modify: `web/src/features/tasks/TaskList.tsx`, `TaskRow.tsx`, `GroupHeader.tsx`, `TaskListPage.tsx:158-176,330-345`, `TaskList.module.css`, `TaskRow.module.css`
- Create: `web/src/features/tasks/TaskList.dnd.test.tsx`

**Interfaces:**
- Consumes: Task 5 exports.
- Produces: `TaskList` prop `onDrop(request: Exclude<DropRequest, null>): void` and `onDragStart(id: string): void`; `TaskRow` props `dragHandle?: { ref: (el: HTMLElement | null) => void; attributes: Record<string, unknown>; listeners: Record<string, unknown> }`, `dragging?: boolean`, `dropSide?: Side | null`, `droppable?: boolean`; `GroupHeader` prop `over?: boolean`. Row element attributes: `data-dragging="true"` while the source, `data-drop-side="before" | "after"` on the row under the pointer; header `data-drop-over="true"`.

- [x] **Step 1: Write failing tests** in `TaskList.dnd.test.tsx` using `mockDndKit()`, `mockViewport(1280)`, `renderApp("/p/MOD")`, `writes`, `holdWrites`, `failWith500`:
  - `finePointerMarksRowsDraggable`: every row has `data-draggable="true"`.
  - `coarsePointerDisablesDrag`: `mockViewport(390)` → no `data-draggable` anywhere and no `DndContext` handlers registered.
  - `dragStartSelectsTheRow`: `start("row:<MOD-2 id>")` → `aria-selected="true"` on the MOD-2 row.
  - `sameGroupDropPostsMove`: with MOD-3 set to P2 before rendering, `end("row:<MOD-3 id>", "row:<MOD-2 id>", before)` → `writes` has `POST MOD-3 {before:"MOD-2"}`; `rowIdsIn("P2")` is `["MOD-3","MOD-2"]` before the write resolves.
  - `crossGroupDropPatchesWithPosition`: `end("row:<MOD-2 id>", "row:<MOD-1 id>", before)` → `PATCH MOD-2 {priority:"P0", before:"MOD-1"}`; `rowIdsIn("P0")` is `["MOD-2","MOD-1"]` while held.
  - `headerDropPatchesFieldOnly`: in `group=status`, `end("row:<MOD-2 id>", "group:<key of Canceled>")` → `PATCH MOD-2 {status:"Canceled"}` without `before`/`after`.
  - `rejectedDropRevertsAndToasts`: `server.use(failWith500("patch", "*/api/v1/tasks/:id"))`, cross-group drop → after settle MOD-2 is back in P2 and a toast with `role="alert"` containing `database is locked` is shown.
  - `finishedRowIsNotADropTarget`: with `done=true`, MOD-4's row has no `data-droppable` (or `useDroppable` was called with `disabled: true`; assert through the stub's recorded options).
- [x] **Step 2: Run** `pnpm --dir web test -- TaskList.dnd`; expect failures.
- [x] **Step 3: Implement.** `TaskList` wraps the groups in `DndContext` (only when `finePointer()`; otherwise renders exactly as before) with `dragSensors()`, `collisionDetection={pointerWithin}`, `onDragStart` → `onDragStart(taskId)`, `onDragOver` → store `{overId, side}` in state using `sideOf`, `onDragEnd` → `planDrop(groups, draggedDisplayId, target)` and `onDrop` when non-null, `onDragCancel` → clear. Droppable ids `row:<task.id>` and `group:<group.key>`; `TaskRow` calls `useDraggable({ id: "row:"+task.id })` and `useDroppable({ id, disabled: !droppable })` inside a small `DraggableTaskRow` wrapper so `TaskRow` itself stays dumb (keep the wrapper in `TaskList.tsx`). `DragOverlay` renders the display ID and title of the active task. `TaskListPage` passes `onDragStart={(id) => selection.select(id)}` and `onDrop` that calls `moveTask.mutate` or `updateTask.mutate`, guarded by `isOnline()`. CSS: `[data-dragging]` opacity .4; `[data-drop-side="before"]` a 2 px top border in the accent color, `after` bottom border; `[data-drop-over]` header background tint.
- [x] **Step 4: Run** `pnpm --dir web test && pnpm --dir web lint`; all slice 2 tests must still pass without edits.
- [x] **Step 5: Commit** `feat(web): drag tasks within and across groups`.

### Task 7: Web: drag handles for milestones, statuses, task types

**Files:**
- Modify: `web/src/components/dnd/ReorderList.tsx` (add the React half), `web/src/features/milestones/MilestonesScreen.tsx`, `MilestoneRow.tsx:69`, `web/src/features/settings/RankedList.tsx`, the two `.module.css` files
- Test: `web/src/features/milestones/MilestonesScreen.test.tsx`, `web/src/features/settings/StatusesSection.test.tsx`

**Interfaces:**
- Produces:
  ```ts
  export function ReorderList(props: { onMove(id: string, move: MoveInput): void; children: ReactNode }): JSX.Element;
  // Inside a ReorderList. Row node gets the droppable ref; the handle gets the draggable ref and listeners.
  export function useReorderRow(id: string): {
    rowRef: (el: HTMLElement | null) => void;
    handleRef: (el: HTMLElement | null) => void;
    handleProps: Record<string, unknown>; // listeners + attributes + aria-label "Drag to reorder"
    dragging: boolean;
    dropSide: Side | null;
  };
  ```
  `ReorderList` renders its children as given when `finePointer()` is false and `useReorderRow` then returns inert values. Only the open milestones list is reorderable; completed milestones keep buttons only.

- [x] **Step 1: Write failing tests** (with `mockDndKit`, `mockViewport(1280)`): in `MilestonesScreen.test.tsx` `dragHandleDropSendsBeforeOverId` (`end("<id of 0.3.0>", "<id of 0.2.0>", before)` → `POST <0.3.0 id> {before: <0.2.0 id>}`) and `dropOnSelfSendsNothing`; in `StatusesSection.test.tsx` `dragDropSendsAfter` (`end(Done, Todo, after)` → `POST Done {after: Todo}`); a `coarsePointerKeepsButtonsOnly` test in one of them asserting no handle has `aria-label="Drag to reorder"` at 390 px.
- [x] **Step 2: Run** `pnpm --dir web test -- Milestones Statuses`; expect failures.
- [x] **Step 3: Implement** `ReorderList`/`useReorderRow` over `DndContext` + `useDraggable` + `useDroppable` (`pointerWithin`, `dragSensors()`, `sideOf`, `planReorder`), then use them: `MilestonesScreen` wraps the open `<ul>` in `ReorderList` with `onMove={(id, move) => moveMilestone.mutate({ id, move })}`; `MilestoneRow` and `RankedList` items take `rowRef` on the `<li>` and render the `GripVertical` inside a `<span ref={handleRef} {...handleProps} className={styles.handle}>`. Reuse the Task 6 CSS attribute names (`data-dragging`, `data-drop-side`).
- [x] **Step 4: Run** `pnpm --dir web test && pnpm --dir web lint && make web-size`; expect green and under budget.
- [x] **Step 5: Commit** `feat(web): drag milestones, statuses and task types by their handle`.

### Task 8: End to end flow, spec amendments, plan hygiene

**Files:**
- Create: `web/e2e/dnd.spec.ts`
- Modify: `docs/superpowers/specs/2026-10-24-fuda-design.md` (sections 4.4 rank sentence, 4.9, 4.11 if the README file is worth a word, 4.13, 5), `docs/superpowers/specs/2026-10-24-fuda-web-design.md` (4.3, 4.5, 4.6 pointers), `README.md` (key table: add a line "Drag a row to reorder or regroup"), `AGENTS.md` status, this plan's checkboxes.

- [x] **Step 1: Write the e2e test** `dnd.spec.ts`: `openProject`; pick the last row of group `P1` (as `triage.spec.ts` does) and the first row of `P0`; `source.hover()`, `page.mouse.down()`, move in 10 steps to 4 px above the target's vertical center (`boundingBox()`), `page.mouse.up()`; expect the dragged id to be the first `option` inside group `P0`, its priority chip to read `P0`, and `aria-selected="true"`. Reload and expect the same order (the server persisted it).
- [x] **Step 2: Run** `make web-e2e`; expect the new test to pass with the others (4 + 1).
- [x] **Step 3: Amend the documents** as spec 4.6 lists: main design section 5 (`3. Polish: drag and drop, Markdown export (backup command and launchd templates shipped in slice 1; webhook delivery moved to slice 4)`), 4.13 (one sentence: delivery deferred, table written today), 4.9 and web design 4.3/4.5/4.6 (one-line pointer to the polish spec), README key table, `AGENTS.md` "Status" paragraph (slice 3 merged; next is slice 4: offline write queue, webhook delivery, agent launching).
- [x] **Step 4: Run** `make ci`; quote the result.
- [x] **Step 5: Commit** `docs: close slice 3 and point the designs at the polish spec`.
