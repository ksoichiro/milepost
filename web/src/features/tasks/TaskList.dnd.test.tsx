import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { act } from "@testing-library/react";
import { expect, test } from "vitest";
import { droppableOptions, mockDndKit } from "../../test/dnd";
import { failWith500, holdWrites, statuses, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";

const before = { active: { top: 0, height: 10 }, over: { top: 0, height: 100 } };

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
    .find((candidate) => within(candidate).queryByText(displayId) !== null);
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

test("coarsePointerDisablesDrag", async () => {
  const dnd = mockDndKit();
  mockViewport(390);
  renderApp("/p/MOD");
  await waitForRows();

  expect(document.querySelector("[data-draggable]")).toBeNull();
  // No DndContext is mounted, so a drop event has nobody to reach.
  dnd.end(`row:${idOf("MOD-2")}`, `row:${idOf("MOD-1")}`, before);
  expect(writes).toEqual([]);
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

  act(() => dnd.end(`row:${idOf("MOD-2")}`, `group:${canceled?.id}`));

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
