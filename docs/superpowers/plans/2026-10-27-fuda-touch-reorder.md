# fuda touch reorder Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every list that can be dragged with a mouse can also be dragged by touch, from a grip, including past the visible edge of the list.

**Architecture:** `ReorderList` and `TaskList` stop skipping their `DndContext` on a coarse pointer. The ranked lists (statuses, task types, milestones) already draw a grip, which becomes active. Task rows keep the whole-row drag source on a fine pointer and get a grip as the drag source on a coarse one; the row stays the drop target. dnd-kit's pointer sensor and default auto-scroll do the rest, verified with real touch input in Playwright through CDP.

**Tech Stack:** React 19, TypeScript, `@dnd-kit/core` (already pinned), Vitest + Testing Library, Playwright (Chromium).

**Spec:** `docs/superpowers/specs/2026-10-27-fuda-touch-reorder-design.md` (extends `docs/superpowers/specs/2026-10-25-fuda-polish-design.md`).

## Global Constraints

- No new dependency. Existing pins stay; nothing is downgraded.
- Gzipped entry bundle stays within 256000 bytes (`make web-size`).
- Fine pointer behavior is unchanged: whole task row is the drag source, no grip on task rows, existing grips look the same.
- Each drop still sends exactly one request with an optimistic update (polish design 4.3).
- Grips are not focusable and are `aria-hidden="true"`.
- Grip touch target at least 24 by 24 CSS px; existing grips get it under `(pointer: coarse)` only.
- On grips: `touch-action: none`, `user-select: none`, `-webkit-touch-callout: none`, context menu suppressed.
- Device that must work: the owner's Android phone in Chrome.
- English identifiers and comments, Conventional Commits, files end with a newline. Tracker IDs never go into the repository.
- Do not commit without the operator's go-ahead unless they delegated the run of tasks.

## Review Focus

1. A tap on a task grip on a phone must not open the detail page (the row's click navigates there). Test in Task 2.
2. A vertical swipe that starts on a task row's text, not its grip, must scroll and never start a drag or send a write. Test in Task 3.
3. A drop after auto-scroll must land where the insertion line was, not where the target was before scrolling. Test in Task 3 (asserts the final position).
4. The mouse drag on desktop must keep working from anywhere on the row. Covered by the existing `web/e2e/dnd.spec.ts` and the fine-pointer tests in `TaskList.dnd.test.tsx`, which must stay green unchanged.
5. A long press on a grip must not open the browser's context menu. Test in Tasks 1 and 2 (`fireEvent.contextMenu` returns `false`); the callout and text selection are checked on the phone in Task 4.

---

### Task 1: Activate the ranked-list grips on touch

**Files:**
- Modify: `web/src/components/dnd/ReorderList.tsx` (drop the `finePointer()` early return and its import; update the header comment)
- Modify: `web/src/components/dnd/reorder.ts` (`ReorderContext` comment; add `onContextMenu` to `handleProps`)
- Modify: `web/src/lib/pointer.ts` (comment: the pointer kind now chooses the task drag source, it no longer turns drag off)
- Modify: `web/src/features/settings/SettingsScreen.module.css`, `web/src/features/milestones/MilestoneRow.module.css` (`.handle[data-drag-handle]` gesture rules and the coarse-only target size)
- Modify: `docs/superpowers/specs/2026-10-25-fuda-polish-design.md` (touch non-goal in section 2 and section 4.1 point to the touch reorder design)
- Test: `web/src/features/settings/StatusesSection.test.tsx`, `web/src/features/milestones/MilestonesScreen.test.tsx`

**Interfaces:**
- Consumes: `mockDndKit()` from `web/src/test/dnd.ts`, `mockViewport(width)` from `web/src/test/viewport.ts` (390 means coarse).
- Produces: `handleProps` from `useReorderRow` now also carries `onContextMenu(event)` that calls `event.preventDefault()`. Task 2 uses the same behavior on the task grip.

- [ ] **Step 1: Write the failing tests**

In `StatusesSection.test.tsx`, replace `coarsePointerKeepsButtonsOnly` (the spec reverses that requirement; this is not weakening a test) with:

```tsx
test("coarsePointerActivatesHandleAndKeepsButtons", async () => {
  mockViewport(390);
  const dnd = mockDndKit();
  renderApp("/p/MOD/settings");

  const row = await rowOf("Todo");
  const handle = row.querySelector('[data-drag-handle="true"]');
  expect(handle).not.toBeNull();
  expect(fireEvent.contextMenu(handle as Element)).toBe(false);
  expect(within(row).getByRole("button", { name: "Move up" })).toBeInTheDocument();
  expect(within(row).getByRole("button", { name: "Move down" })).toBeInTheDocument();

  // The same drop as dragDropSendsAfter.
  dnd.start(idOfStatus("Done"));
  // The pointer went down at y=20 and moved to y=80, below the center.
  dnd.end(idOfStatus("Done"), idOfStatus("Todo"), {
    clientY: 20,
    deltaY: 60,
    over: { top: 0, height: 100 },
  });
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "POST", id: idOfStatus("Done"), body: { after: idOfStatus("Todo") } }),
  );
});
```

Add `fireEvent` to the `@testing-library/react` import.

In `MilestonesScreen.test.tsx`, add `coarsePointerDragHandleDropSendsBeforeOverId`: the existing `dragHandleDropSendsBeforeOverId` body with `mockViewport(390)`, same expectations (handle on open rows, none on completed rows, POST `{ before: <0.2.0 id> }`).

- [ ] **Step 2: Run them to verify they fail**

Run: `pnpm --dir web exec vitest run src/features/settings/StatusesSection.test.tsx src/features/milestones/MilestonesScreen.test.tsx`
Expected: the two new tests FAIL (no `[data-drag-handle="true"]` at 390 px); all others PASS.

- [ ] **Step 3: Implement**

- `ReorderList`: always render the provider and `DndContext`. Hooks already run before the old early return, so only the return and the import go.
- `handleProps`: add `onContextMenu: (event: Event) => event.preventDefault()`.
- CSS, both files: on `.handle[data-drag-handle]` add `user-select: none; -webkit-user-select: none; -webkit-touch-callout: none;`. Add `@media (pointer: coarse) { .handle[data-drag-handle] { min-width: 24px; min-height: 24px; align-items: center; justify-content: center; } }`.
- Polish design: in section 2 replace the touch bullet with one line pointing to `2026-10-27-fuda-touch-reorder-design.md`; in section 4.1 add "Superseded by the touch reorder design, section 4.1." at the top.

- [ ] **Step 4: Run the web tests**

Run: `pnpm --dir web exec vitest run`
Expected: PASS. `TaskList.dnd.test.tsx > coarsePointerDisablesDrag` still passes here (TaskList is unchanged until Task 2).

- [ ] **Step 5: Commit**

```bash
git add web/src/components/dnd web/src/lib/pointer.ts web/src/features/settings web/src/features/milestones docs/superpowers/specs/2026-10-25-fuda-polish-design.md
git commit -m "feat(web): drag statuses, types and milestones by touch"
```

### Task 2: Task row grip on a coarse pointer

**Files:**
- Modify: `web/src/features/tasks/TaskRow.tsx` (`DragHandle` type, grip element)
- Modify: `web/src/features/tasks/TaskRow.module.css` (`.grip`, stacked placement)
- Modify: `web/src/features/tasks/TaskList.tsx` (always render `DndContext` and the droppable headers; pass the grip ref on a coarse pointer)
- Test: `web/src/features/tasks/TaskList.dnd.test.tsx`

**Interfaces:**
- Consumes: Task 1's `onContextMenu` behavior (repeat it on the grip; the task row does not use `useReorderRow`).
- Produces:

```ts
type DragHandle = {
  // Drop target, and also the drag source when gripRef is absent.
  ref: (el: HTMLElement | null) => void;
  listeners: Record<string, unknown> | undefined;
  // Present on a coarse pointer: the grip is the drag source.
  gripRef?: (el: HTMLElement | null) => void;
};
```

  The grip is `<span className={styles.grip} data-drag-handle="true" aria-hidden="true">` with a `GripVertical` icon (size 16, as in `RankedList`), first child of the row. Listeners go on the grip when `gripRef` is set and on the row otherwise; in both cases they are left off while `editing !== null`.

- [ ] **Step 1: Write the failing tests**

Replace `coarsePointerDisablesDrag` (the spec reverses it) with these, all at `mockViewport(390)` unless stated. `grip(displayId)` is a local helper returning `row(displayId).querySelector('[data-drag-handle="true"]')`, throwing if null.

- `coarsePointerPutsListenersOnTheGrip`: every row has a grip; every grip has `data-drag-listeners="true"`; no row has `data-drag-listeners`.
- `coarsePointerGripDropPostsMove`: `sameGroupDropPostsMove` with the viewport changed to 390; same expected write.
- `coarsePointerCrossGroupDropPatches`: `crossGroupDropPatchesWithPosition` at 390; same expected write.
- `gripClickDoesNotSelectOrOpen`: `const { router } = renderApp("/p/MOD")`; `await user.click(grip("MOD-1"))`; expect `router.state.location.pathname` to be `"/p/MOD"` and `row("MOD-1")` to have `aria-selected="false"`.
- `gripSuppressesContextMenu`: `expect(fireEvent.contextMenu(grip("MOD-1"))).toBe(false)`.
- `gripInTitleEditHasNoListeners`: the coarse twin of `rowInTitleEditHasNoDragListeners`; enter the edit the way the phone does it (read `TaskRow` for the phone's edit entry; if the phone has no inline title edit, drop this test and say so in the commit body). After the edit opens, the grip is still in the row and has no `data-drag-listeners`.
- `finePointerRendersNoGrip` (1280): no `[data-drag-handle]` inside any row; rows keep `data-drag-listeners="true"`.

- [ ] **Step 2: Run them to verify they fail**

Run: `pnpm --dir web exec vitest run src/features/tasks/TaskList.dnd.test.tsx`
Expected: the coarse tests FAIL (no grip); `finePointerRendersNoGrip` and the existing fine tests PASS.

- [ ] **Step 3: Implement**

- `TaskList`: remove `if (!fine) return list;` and the `fine ?` branches so headers are always `DroppableGroupHeader` and rows always `DraggableTaskRow`. Pass `fine` to `DraggableTaskRow`; when false it passes `ref: setDropRef` and `gripRef: setDragRef` (both stable, as today), else today's combined ref. Update the comment above `DraggableTaskRow`.
- `TaskRow`: render the grip when `dragHandle?.gripRef` is set. The grip's `onClick` and `onDoubleClick` call `event.stopPropagation()`; `onContextMenu` calls `event.preventDefault()`.
- CSS `.grip`: `display: inline-flex; flex: none; align-items: center; justify-content: center; min-width: 24px; min-height: 24px; color: var(--fg-muted); touch-action: none; user-select: none; -webkit-user-select: none; -webkit-touch-callout: none;`. Stacked layout: `.row[data-layout="stacked"] .grip { order: 0; }` so it starts line one before the status dot.

- [ ] **Step 4: Run the web checks**

Run: `pnpm --dir web exec vitest run && pnpm --dir web lint`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/features/tasks
git commit -m "feat(web): drag tasks by a grip on touch screens"
```

### Task 3: Playwright flows with real touch input

**Files:**
- Create: `web/e2e/touch.ts` (CDP touch helper)
- Create: `web/e2e/touch-dnd.spec.ts`

**Interfaces:**
- Consumes: `openProject`, `rows`, `expect`, `test` from `web/e2e/fixtures.ts`; the grip selector `[data-drag-handle="true"]` from Tasks 1 and 2.
- Produces:

```ts
export type Point = { x: number; y: number };
export async function touchscreen(page: Page): Promise<{
  down(at: Point): Promise<void>;
  move(to: Point, steps?: number): Promise<void>; // interpolates from the last point
  up(): Promise<void>;
}>;
```

  Built on `page.context().newCDPSession(page)` and `Input.dispatchTouchEvent` (`touchStart`, `touchMove`, `touchEnd`, one touch point).

- [ ] **Step 1: Write the flows**

`test.use({ ...devices["Pixel 7"] })` at the top of the spec. Each flow starts with `expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true)`; if that fails, stop and report instead of switching to mouse input.

- `touch: drag a task by its grip within a group and keep it after reload`: in group `P2`, take the last row's grip; down at its center, move 10 px up in 3 steps (clears the activation distance), move to 4 px above the first P2 row's center in 10 steps, wait for the `POST .../move` response, up. Expect the dragged task first in P2, still first after `page.reload()`.
- `touch: a swipe on a row's text scrolls and does not drag`: record non-GET requests with `page.on("request")`; down at the title of the first row, move 300 px up in 10 steps, up. Expect `window.scrollY` (or the list's scroll container, whichever scrolls on the phone) to have increased, no `[data-dragging]` at any point after the move, and no non-GET request.
- `touch: drag past the visible edge scrolls and drops where the line is`: take the first row of `P0` by its grip; move to 10 px above the bottom of the viewport; keep sending small moves (1 px back and forth, about every 50 ms) until the first row of group `P3` is inside the viewport (poll its bounding box, timeout 10 s); move to 4 px above its center; wait for the `PATCH /api/v1/tasks/...` response; up. Expect the dragged task to be the first row of P3 and to show `Priority P3`.
- `touch: drag a status by its grip`: open `/p/MOD/settings`, drag the `Done` status's grip above `Todo`; expect the `POST` move response and the new order after reload.

- [ ] **Step 2: Run them**

Run: `make web-e2e`
Expected: the new flows PASS and all existing flows still pass. To see that the touch input really exercises `touch-action`, temporarily remove `touch-action: none` from `.grip` and check that the grip drag flows fail, then restore it. If a flow fails only because auto-scroll does not reach the scroll container, set `autoScroll` options on the `DndContext` in `TaskList` (spec 4.4) and note why in a comment.

- [ ] **Step 3: Verify the whole suite**

Run: `make ci && make web-size`
Expected: both PASS; quote the summary lines.

- [ ] **Step 4: Commit**

```bash
git add web/e2e/touch.ts web/e2e/touch-dnd.spec.ts
git commit -m "test(web): drag by touch in Playwright through CDP touch events"
```

### Task 4: Owner check on the Android phone, then docs

**Files:**
- Modify (only if tuning is needed): `web/src/components/dnd/reorder.ts` (`useDragSensors` activation distance), `web/src/features/tasks/TaskList.tsx` (`autoScroll`), the grip CSS
- Modify: `docs/superpowers/specs/2026-10-27-fuda-touch-reorder-design.md` (status line)
- Modify: `AGENTS.md` (status section, one line)

**Interfaces:**
- Consumes: everything above.
- Produces: nothing new.

- [ ] **Step 1: Start the preview**

Run `make preview` outside the sandbox and paste the URL twice (Markdown link and code block), as `AGENTS.md` asks.

- [ ] **Step 2: Ask the owner to try on the Android phone**

Ask for: a task drag inside a priority group, a drag into another group, a drag past the bottom edge, a long press on a grip (no menu, no text selection), scrolling the list from row text, a tap on a grip (no detail page), and a drag in statuses, task types and milestones. Stop and wait for the answer.

- [ ] **Step 3: Tune from the feedback**

For each reported problem, change the matching knob (activation distance, `autoScroll` threshold or acceleration, grip size), with a comment that says what the phone showed. Add or adjust a test when the fix is testable. Rerun `make ci`, rerun `make preview`, and ask again. Repeat until the owner says it works.

- [ ] **Step 4: Docs**

Spec status line: `Status: implemented.` `AGENTS.md` status section: one sentence that touch drag and drop is in, with the spec and plan paths, like the other features there.

- [ ] **Step 5: Verify and commit**

Run: `make ci`
Expected: PASS; quote the summary.

```bash
git add AGENTS.md docs/superpowers/specs/2026-10-27-fuda-touch-reorder-design.md web/src
git commit -m "docs: record touch drag and drop as shipped"
```

(If Step 3 changed code, commit that first as `fix(web): tune touch drag from the phone check`.)
