import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
// Installs the @dnd-kit/core mock, so it comes before anything that imports it.
import { mockDndKit } from "../../test/dnd";
import { statuses, taskTypes, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { mockViewport } from "../../test/viewport";
import { selectOption } from "../../test/select";

async function rowOf(name: string): Promise<HTMLElement> {
  const list = await screen.findByRole("list", { name: "Statuses" });
  const item = within(list).getByDisplayValue(name).closest("li");
  if (!item) throw new Error(`no row for ${name}`);
  return item;
}

test("moveUpSendsBeforePreviousId", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const row = await rowOf("Todo");
  await user.click(within(row).getByRole("button", { name: "Move up" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "01STATUS1",
      body: { before: "01STATUS0" },
    }),
  );
});

test("deleteInUseShowsReplacePickerAndRetriesWithReplaceWith", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const row = await rowOf("Todo");
  await user.click(within(row).getByRole("button", { name: "Delete" }));

  // MOD-2 is a Todo task, so the first attempt is refused.
  const picker = await screen.findByRole("group", { name: "Move tasks before deleting" });
  expect(writes).toContainEqual({ method: "DELETE", id: "01STATUS1", body: null });
  await selectOption(user, within(picker).getByLabelText("Move tasks to"), "In Progress");
  await user.click(within(picker).getByRole("button", { name: "Delete and move" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "DELETE",
      id: "01STATUS1",
      body: { replace_with: "01STATUS2" },
    }),
  );
  await waitFor(() => expect(screen.queryByDisplayValue("Todo")).not.toBeInTheDocument());
  expect(screen.queryByRole("group", { name: "Move tasks before deleting" })).toBeNull();
});

test("lastDoneStatusDeleteDisabled", async () => {
  renderApp("/p/MOD/settings");

  const tip = "At least one done/canceled status is required";
  for (const name of ["Done", "Canceled"]) {
    const button = within(await rowOf(name)).getByRole("button", { name: "Delete" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("title", tip);
  }
  // The default status has its own reason.
  const backlog = within(await rowOf("Backlog")).getByRole("button", { name: "Delete" });
  expect(backlog).toBeDisabled();
  expect(backlog).toHaveAttribute("title", "The default status cannot be deleted");
  expect(within(await rowOf("Todo")).getByRole("button", { name: "Delete" })).toBeEnabled();
});

test("addStatusPostsNameAndCategory", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  await screen.findByRole("list", { name: "Statuses" });
  await user.type(screen.getByLabelText("Status name"), "Review");
  await selectOption(user, screen.getByLabelText("Status category"), "in_progress");
  await user.click(screen.getByRole("button", { name: "Add status" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/statuses",
      body: { name: "Review", category: "in_progress" },
    }),
  );
  expect(await screen.findByDisplayValue("Review")).toBeInTheDocument();
});

test("addStatusOffersWaitingCategory", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  await screen.findByRole("list", { name: "Statuses" });
  await user.type(screen.getByLabelText("Status name"), "On hold");
  await selectOption(user, screen.getByLabelText("Status category"), "waiting");
  await user.click(screen.getByRole("button", { name: "Add status" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/statuses",
      body: { name: "On hold", category: "waiting" },
    }),
  );
});

function idOfStatus(name: string): string {
  const found = statuses.find((status) => status.name === name);
  if (!found) throw new Error(`no status ${name}`);
  return found.id;
}

test("dragDropSendsAfter", async () => {
  mockViewport(1280);
  const dnd = mockDndKit();
  renderApp("/p/MOD/settings");

  const row = await rowOf("Done");
  expect(row.querySelector('[data-drag-handle="true"]')).not.toBeNull();

  dnd.start(idOfStatus("Done"));
  // The pointer went down at y=20 and moved to y=80, below the center.
  dnd.end(idOfStatus("Done"), idOfStatus("Todo"), {
    clientY: 20,
    deltaY: 60,
    over: { top: 0, height: 100 },
  });

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: idOfStatus("Done"),
      body: { after: idOfStatus("Todo") },
    }),
  );
});

test("coarsePointerActivatesHandleAndKeepsButtons", async () => {
  mockViewport(390);
  const dnd = mockDndKit();
  renderApp("/p/MOD/settings");

  const row = await rowOf("Todo");
  const handle = row.querySelector('[data-drag-handle="true"]');
  expect(handle).not.toBeNull();
  // A long press must not open the browser's menu over the handle.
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
    expect(writes).toContainEqual({
      method: "POST",
      id: idOfStatus("Done"),
      body: { after: idOfStatus("Todo") },
    }),
  );
});

test("dragStateShowsOnRows", async () => {
  mockViewport(1280);
  const dnd = mockDndKit();
  renderApp("/p/MOD/settings");
  await rowOf("Done");

  // The mock keeps the handlers of the DndContext that rendered last, which on
  // this screen is the task types list. It uses the same RankedList rows.
  const rowOfType = (name: string) => {
    const item = screen.getByDisplayValue(name).closest("li");
    if (!item) throw new Error(`no row for ${name}`);
    return item;
  };
  const typeId = (name: string) => {
    const found = taskTypes.find((type) => type.name === name);
    if (!found) throw new Error(`no type ${name}`);
    return found.id;
  };

  act(() => dnd.start(typeId("Step")));
  // The pointer is in the lower half of Task, so the drop lands after it.
  act(() =>
    dnd.move(typeId("Step"), typeId("Task"), {
      clientY: 20,
      deltaY: 60,
      over: { top: 0, height: 100 },
    }),
  );

  expect(rowOfType("Step")).toHaveAttribute("data-dragging", "true");
  expect(rowOfType("Task")).not.toHaveAttribute("data-dragging");
  expect(rowOfType("Task")).toHaveAttribute("data-drop-side", "after");
  expect(rowOfType("Step")).not.toHaveAttribute("data-drop-side");
});
