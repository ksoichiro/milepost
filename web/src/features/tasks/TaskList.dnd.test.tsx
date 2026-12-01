import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { act } from "@testing-library/react";
import { expect, test } from "vitest";
import { droppableOptions, mockDndKit } from "../../test/dnd";
import { failWith500, holdWrites, statuses, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";
import { taskIdText } from "../../test/taskId";

// The pointer went down at y=80 and moved up to y=20, above the center of a
// 100px target that starts at the top.
const before = { clientY: 80, deltaY: -60, over: { top: 0, height: 100 } };

function idOf(displayId: string): string {
  const found = tasks.find((task) => task.display_id === displayId);
  if (!found) throw new Error(`no task ${displayId}`);
  return found.id;
}

async function waitForRows() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
}

function row(displayId: string) {
  const found = screen
    .getAllByRole("option")
    .find((candidate) => within(candidate).queryByText(taskIdText(displayId)) !== null);
  if (!found) throw new Error(`no row for ${displayId}`);
  return found;
}

function rowIdsIn(groupName: string) {
  return within(screen.getByRole("group", { name: groupName }))
    .getAllByRole("option")
    .map((candidate) => candidate.firstElementChild?.textContent);
}

test("finePointerMarksRowsDraggable", async () => {
  mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD");
  await waitForRows();

  const rows = screen.getAllByRole("option");
  expect(rows.length).toBeGreaterThan(0);
  for (const candidate of rows) expect(candidate).toHaveAttribute("data-draggable", "true");
});

// The grip that drags a task on a touch screen.
function grip(displayId: string): HTMLElement {
  const found = row(displayId).querySelector<HTMLElement>('[data-drag-handle="true"]');
  if (!found) throw new Error(`no grip in ${displayId}`);
  return found;
}

test("coarsePointerPutsListenersOnTheGrip", async () => {
  mockDndKit();
  mockViewport(390);
  renderApp("/p/MOD");
  await waitForRows();

  for (const candidate of screen.getAllByRole("option")) {
    expect(candidate).not.toHaveAttribute("data-drag-listeners");
    const handle = candidate.querySelector('[data-drag-handle="true"]');
    expect(handle).toHaveAttribute("data-drag-listeners", "true");
    expect(handle).toHaveAttribute("aria-hidden", "true");
  }
});

test("coarsePointerGripDropPostsMove", async () => {
  const dnd = mockDndKit();
  mockViewport(390);
  const changelog = tasks.find((task) => task.display_id === "MOD-3");
  if (changelog) changelog.priority = "P2";
  renderApp("/p/MOD");
  await waitForRows();

  act(() => dnd.end(`row:${idOf("MOD-3")}`, `row:${idOf("MOD-2")}`, before));

  await waitFor(() =>
    expect(writes).toEqual([{ method: "POST", id: "MOD-3", body: { before: "MOD-2" } }]),
  );
});

test("coarsePointerCrossGroupDropPatches", async () => {
  const dnd = mockDndKit();
  mockViewport(390);
  renderApp("/p/MOD");
  await waitForRows();

  act(() => dnd.end(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-1")}`, before));

  await waitFor(() =>
    expect(writes).toEqual([
      { method: "PATCH", id: "MOD-2", body: { priority: "P0", before: "MOD-1" } },
    ]),
  );
});

test("gripClickDoesNotSelectOrOpen", async () => {
  mockDndKit();
  mockViewport(390);
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();

  await user.click(grip("MOD-1"));

  expect(router.state.location.pathname).toBe("/p/MOD");
  expect(row("MOD-1")).toHaveAttribute("aria-selected", "false");
});

test("gripSuppressesContextMenu", async () => {
  mockDndKit();
  mockViewport(390);
  renderApp("/p/MOD");
  await waitForRows();

  expect(fireEvent.contextMenu(grip("MOD-1"))).toBe(false);
});

test("gripInChipEditHasNoListeners", async () => {
  mockDndKit();
  mockViewport(390);
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  // A phone opens a chip's picker by tapping it; a title edit needs a double
  // tap, which the row's tap to open the detail gets first.
  await user.click(within(row("MOD-2")).getByRole("button", { name: /^Priority/ }));

  // The picker opens as a modal sheet, which hides the rows from role queries.
  const gripOf = (displayId: string) =>
    document.querySelector(`[data-task-id="${idOf(displayId)}"] [data-drag-handle="true"]`);
  await waitFor(() => expect(gripOf("MOD-2")).not.toHaveAttribute("data-drag-listeners"));
  expect(gripOf("MOD-1")).toHaveAttribute("data-drag-listeners", "true");
});

test("finePointerRendersNoGrip", async () => {
  mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD");
  await waitForRows();

  for (const candidate of screen.getAllByRole("option")) {
    expect(candidate.querySelector("[data-drag-handle]")).toBeNull();
    expect(candidate).toHaveAttribute("data-drag-listeners", "true");
  }
});

test("dragStartSelectsTheRow", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD");
  await waitForRows();

  act(() => dnd.start(`row:${idOf("MOD-2")}`));

  await waitFor(() => expect(row("MOD-2")).toHaveAttribute("aria-selected", "true"));
});

test("sameGroupDropPostsMove", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  const changelog = tasks.find((task) => task.display_id === "MOD-3");
  if (changelog) changelog.priority = "P2";
  renderApp("/p/MOD");
  await waitForRows();
  const release = holdWrites();

  act(() => dnd.end(`row:${idOf("MOD-3")}`, `row:${idOf("MOD-2")}`, before));

  await waitFor(() => expect(rowIdsIn("P2")).toEqual(["MOD-3", "MOD-2"]));
  release();
  await waitFor(() =>
    expect(writes).toEqual([{ method: "POST", id: "MOD-3", body: { before: "MOD-2" } }]),
  );
});

test("crossGroupDropPatchesWithPosition", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD");
  await waitForRows();
  const release = holdWrites();

  act(() => dnd.end(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-1")}`, before));

  await waitFor(() => expect(rowIdsIn("P0")).toEqual(["MOD-2", "MOD-1"]));
  release();
  await waitFor(() =>
    expect(writes).toEqual([
      { method: "PATCH", id: "MOD-2", body: { priority: "P0", before: "MOD-1" } },
    ]),
  );
});

test("headerDropPatchesFieldOnly", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD?group=status");
  await waitForRows();
  const canceled = statuses.find((status) => status.name === "Canceled");
  if (!canceled) throw new Error("no Canceled status in the fixture");

  act(() => dnd.end(`row:${idOf("MOD-2")}`, `group:${canceled.id}`));

  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { status: "Canceled" } }]),
  );
});

test("rejectedDropRevertsAndToasts", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  server.use(failWith500("patch", "*/api/v1/tasks/:id"));
  renderApp("/p/MOD");
  await waitForRows();

  act(() => dnd.end(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-1")}`, before));

  expect(await screen.findByRole("alert")).toHaveTextContent("database is locked");
  await waitFor(() => expect(rowIdsIn("P2")).toEqual(["MOD-2"]));
  expect(rowIdsIn("P0")).toEqual(["MOD-1"]);
});

test("finishedRowIsNotADropTarget", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD?done=true");
  await waitForRows();
  expect(droppableOptions(`row:${idOf("MOD-4")}`)?.disabled).toBeFalsy();

  act(() => dnd.start(`row:${idOf("MOD-2")}`));

  await waitFor(() => expect(droppableOptions(`row:${idOf("MOD-4")}`)?.disabled).toBe(true));
  expect(droppableOptions(`row:${idOf("MOD-1")}`)?.disabled).toBeFalsy();
});

test("rowInTitleEditHasNoDragListeners", async () => {
  mockDndKit();
  mockViewport(1280);
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  expect(row("MOD-2")).toHaveAttribute("data-drag-listeners", "true");

  await user.dblClick(within(row("MOD-2")).getByText("Fix the crafting recipe for the hammer"));

  await within(row("MOD-2")).findByRole("textbox");
  expect(row("MOD-2")).not.toHaveAttribute("data-drag-listeners");
  expect(row("MOD-1")).toHaveAttribute("data-drag-listeners", "true");
});

test("dragMoveTracksTheSideFromThePointer", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  renderApp("/p/MOD");
  await waitForRows();
  const target = { top: 100, height: 40 };

  act(() => dnd.start(`row:${idOf("MOD-2")}`));
  // The pointer went down at y=300 and is now at y=110, above the center.
  act(() =>
    dnd.move(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-1")}`, {
      clientY: 300,
      deltaY: -190,
      over: target,
    }),
  );
  await waitFor(() => expect(row("MOD-1")).toHaveAttribute("data-drop-side", "before"));

  // Crossing the center at y=120 flips the line below the row.
  act(() =>
    dnd.move(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-1")}`, {
      clientY: 300,
      deltaY: -170,
      over: target,
    }),
  );
  await waitFor(() => expect(row("MOD-1")).toHaveAttribute("data-drop-side", "after"));

  // The dragged row and its own group are no-op targets and show no line.
  act(() =>
    dnd.move(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-2")}`, {
      clientY: 300,
      deltaY: -190,
      over: target,
    }),
  );
  await waitFor(() => expect(row("MOD-1")).not.toHaveAttribute("data-drop-side"));
  expect(row("MOD-2")).not.toHaveAttribute("data-drop-side");
  act(() => dnd.move(`row:${idOf("MOD-2")}`, "group:P2"));
  expect(document.querySelector("[data-drop-over]")).toBeNull();
  act(() => dnd.move(`row:${idOf("MOD-2")}`, "group:P0"));
  await waitFor(() => expect(document.querySelector("[data-drop-over]")).not.toBeNull());
});

test("escapeDuringDragKeepsTheDetailOpen", async () => {
  const dnd = mockDndKit();
  mockViewport(1280);
  const { router } = renderApp("/p/MOD/tasks/MOD-1");
  await waitForRows();
  await screen.findByRole("region", { name: "Task MOD-1" });

  act(() => dnd.start(`row:${idOf("MOD-2")}`));
  await waitFor(() => expect(row("MOD-2")).toHaveAttribute("aria-selected", "true"));
  const opened = router.state.location.pathname;
  expect(opened).toMatch(/^\/p\/MOD\/tasks\//);
  act(() => {
    document.body.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
    );
  });

  // dnd-kit cancels the drag on that Escape; the app must not also close the
  // detail pane.
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(router.state.location.pathname).toBe(opened);
  expect(writes).toEqual([]);
});
