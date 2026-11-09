import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
// Installs the @dnd-kit/core mock, so it comes before anything that imports it.
import { droppableOptions, mockDndKit } from "../../test/dnd";
import { renderApp } from "../../test/render";
import { holdWrites, milestones, seedMilestones, writes } from "../../test/handlers";
import { mockViewport } from "../../test/viewport";

beforeEach(seedMilestones);

function rowOf(name: string): HTMLElement {
  const item = screen.getByRole("link", { name }).closest("li");
  if (!item) throw new Error(`no row for ${name}`);
  return item;
}

test("rendersOpenAndCompletedSections", async () => {
  renderApp("/p/MOD/milestones");

  const open = await screen.findByRole("list", { name: "Open milestones" });
  expect(within(open).getAllByRole("listitem").length).toBe(2);
  expect(within(open).getByRole("link", { name: "0.2.0" })).toBeInTheDocument();
  expect(within(open).getByRole("link", { name: "0.3.0" })).toBeInTheDocument();
  expect(within(open).queryByRole("link", { name: "0.1.0" })).not.toBeInTheDocument();

  const summary = screen.getByText(/^Completed/);
  const details = summary.closest("details");
  expect(details).not.toBeNull();
  expect(details?.open).toBe(false);
  expect(within(details as HTMLElement).getByRole("link", { name: "0.1.0" })).toBeInTheDocument();

  // 3 open and 1 done: shown as open / total with a quarter of the bar filled.
  const row = rowOf("0.2.0");
  expect(within(row).getByText("3 / 4")).toBeInTheDocument();
  expect(within(row).getByRole("progressbar")).toHaveAttribute("aria-valuenow", "25");
  expect(within(row).getByLabelText("Target date")).toHaveValue("2026-11-01");
  expect(within(rowOf("0.3.0")).getByRole("progressbar")).toHaveAttribute("aria-valuenow", "0");
});

test("upSendsBeforePreviousId", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  expect(within(rowOf("0.2.0")).getByRole("button", { name: "Move up" })).toBeDisabled();
  expect(within(rowOf("0.3.0")).getByRole("button", { name: "Move down" })).toBeDisabled();

  await user.click(within(rowOf("0.3.0")).getByRole("button", { name: "Move up" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "01MILE2",
      body: { before: "01MILE1" },
    }),
  );
  // The refetched order puts 0.3.0 first.
  await waitFor(() => {
    const names = within(screen.getByRole("list", { name: "Open milestones" }))
      .getAllByRole("link")
      .map((link) => link.textContent);
    expect(names).toEqual(["0.3.0", "0.2.0"]);
  });
});

test("downSendsAfterNextId", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.click(within(rowOf("0.2.0")).getByRole("button", { name: "Move down" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "POST", id: "01MILE1", body: { after: "01MILE2" } }),
  );
});

test("completeSendsCompletedTrue", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.click(within(rowOf("0.3.0")).getByRole("button", { name: "Complete" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "01MILE2", body: { completed: true } }),
  );
  // It moves to the completed section after the refetch.
  await waitFor(() => expect(screen.getByText("Completed (2)")).toBeInTheDocument());
});

test("reopenSendsCompletedFalse", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.click(within(rowOf("0.1.0")).getByRole("button", { name: "Reopen" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "01MILE0", body: { completed: false } }),
  );
});

test("dateChangeSavesAndClearingSendsClearTargetDate", async () => {
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  const undated = within(rowOf("0.3.0")).getByLabelText("Target date");
  // Typing a year digit by digit emits complete dates on the way.
  fireEvent.change(undated, { target: { value: "0002-12-24" } });
  fireEvent.change(undated, { target: { value: "2026-12-24" } });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(writes).toEqual([]);
  fireEvent.blur(undated);
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "01MILE2",
      body: { target_date: "2026-12-24" },
    }),
  );

  const dated = within(rowOf("0.2.0")).getByLabelText("Target date");
  fireEvent.change(dated, { target: { value: "" } });
  fireEvent.blur(dated);
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "01MILE1",
      body: { clear_target_date: true },
    }),
  );
});

test("descriptionAutosavesAfterTyping", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.type(within(rowOf("0.3.0")).getByLabelText("Description"), "Polish");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "01MILE2",
        body: { description: "Polish" },
      }),
    { timeout: 3000 },
  );
});

test("renameAutosavesTheName", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.click(within(rowOf("0.3.0")).getByRole("button", { name: "Rename" }));
  const input = screen.getByLabelText("Name");
  await user.clear(input);
  await user.type(input, "0.3.1");

  await waitFor(
    () =>
      expect(writes).toContainEqual({ method: "PATCH", id: "01MILE2", body: { name: "0.3.1" } }),
    { timeout: 3000 },
  );
});

test("nameClickNavigatesWithMilestoneFilter", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.click(screen.getByRole("link", { name: "0.2.0" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ q: 'milestone:"0.2.0"' });
});

test("addCreatesAndFocusesNewRow", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.click(screen.getByRole("button", { name: "Add milestone" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/milestones",
      body: { name: "New milestone" },
    }),
  );
  const input = await screen.findByLabelText("Name");
  expect(input).toHaveValue("New milestone");
  await waitFor(() => expect(input).toHaveFocus());
});

test("emptyDateWaitsForBlurBeforeClearing", async () => {
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });
  const input = within(rowOf("0.2.0")).getByLabelText("Target date");

  // Chrome reports "" while a segment is half edited.
  fireEvent.change(input, { target: { value: "" } });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(writes).toEqual([]);
  expect(input).toHaveValue("");

  fireEvent.blur(input);
  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "01MILE1", body: { clear_target_date: true } }]),
  );
});

test("newRowEntersEditModeEvenWhenTheListRefetchesFirst", async () => {
  const user = userEvent.setup();
  const { queryClient } = renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });
  const release = holdWrites();

  await user.click(screen.getByRole("button", { name: "Add milestone" }));
  await waitFor(() => expect(writes.length).toBe(1));
  // The row shows up before the create request has resolved.
  await queryClient.invalidateQueries();
  expect(await screen.findByRole("link", { name: "New milestone" })).toBeInTheDocument();
  expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();

  release();
  const input = await screen.findByLabelText("Name");
  await waitFor(() => expect(input).toHaveFocus());
});

function idOfMilestone(name: string): string {
  const found = milestones.find((milestone) => milestone.name === name);
  if (!found) throw new Error(`no milestone ${name}`);
  return found.id;
}

test("dragHandleDropSendsBeforeOverId", async () => {
  mockViewport(1280);
  const dnd = mockDndKit();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  expect(rowOf("0.3.0").querySelector('[data-drag-handle="true"]')).toBeVisible();
  // The completed list keeps its buttons only.
  expect(
    screen
      .getByRole("list", { name: "Completed milestones", hidden: true })
      .querySelector("[data-drag-handle]"),
  ).toBeNull();

  dnd.start(idOfMilestone("0.3.0"));
  // The pointer went down at y=80 and moved to y=20, above the center.
  dnd.end(idOfMilestone("0.3.0"), idOfMilestone("0.2.0"), {
    clientY: 80,
    deltaY: -60,
    over: { top: 0, height: 100 },
  });

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: idOfMilestone("0.3.0"),
      body: { before: idOfMilestone("0.2.0") },
    }),
  );
});

test("coarsePointerDragHandleDropSendsBeforeOverId", async () => {
  mockViewport(390);
  const dnd = mockDndKit();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  expect(rowOf("0.3.0").querySelector('[data-drag-handle="true"]')).toBeVisible();
  // The completed list keeps its buttons only.
  expect(
    screen
      .getByRole("list", { name: "Completed milestones", hidden: true })
      .querySelector("[data-drag-handle]"),
  ).toBeNull();

  dnd.start(idOfMilestone("0.3.0"));
  // The pointer went down at y=80 and moved to y=20, above the center.
  dnd.end(idOfMilestone("0.3.0"), idOfMilestone("0.2.0"), {
    clientY: 80,
    deltaY: -60,
    over: { top: 0, height: 100 },
  });

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: idOfMilestone("0.3.0"),
      body: { before: idOfMilestone("0.2.0") },
    }),
  );
});

test("dropOnSelfSendsNothing", async () => {
  mockViewport(1280);
  const dnd = mockDndKit();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  dnd.start(idOfMilestone("0.2.0"));
  dnd.end(idOfMilestone("0.2.0"), idOfMilestone("0.2.0"));

  // A rejected write would arrive within the same turn, so give it one.
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(writes).toEqual([]);
});

test("phoneShowsTheAskButtonInTheBottomSlot", async () => {
  mockViewport(390);
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  const ask = screen.getByRole("link", { name: "Ask about this project" });
  expect(ask).toHaveAttribute("href", "/p/MOD/ask?new=true");
  // No "New task" button here, so it takes the bottom slot itself.
  expect(ask).not.toHaveAttribute("data-fab-stacked");
});

test("dragStateShowsOnRows", async () => {
  mockViewport(1280);
  const dnd = mockDndKit();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  act(() => dnd.start(idOfMilestone("0.3.0")));
  // The pointer is in the upper half of 0.2.0, so the drop lands before it.
  act(() =>
    dnd.move(idOfMilestone("0.3.0"), idOfMilestone("0.2.0"), {
      clientY: 80,
      deltaY: -60,
      over: { top: 0, height: 100 },
    }),
  );

  expect(rowOf("0.3.0")).toHaveAttribute("data-dragging", "true");
  expect(rowOf("0.2.0")).not.toHaveAttribute("data-dragging");
  expect(rowOf("0.2.0")).toHaveAttribute("data-drop-side", "before");
  // The dragged row is not a drop target for itself.
  expect(rowOf("0.3.0")).not.toHaveAttribute("data-drop-side");
});

test("completedMilestonesAreNotDropTargets", async () => {
  mockViewport(1280);
  mockDndKit();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  // Completed rows sit outside the ReorderList, so they must stay inert.
  expect(droppableOptions(idOfMilestone("0.1.0"))?.disabled).toBe(true);
  expect(droppableOptions(idOfMilestone("0.2.0"))?.disabled).toBe(false);
});

test.each(["0.2.0", "0.1.0"])("confirms and deletes milestone %s", async (name) => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });
  const id = idOfMilestone(name);
  if (name === "0.1.0") await user.click(screen.getByText(/^Completed/));
  await user.click(within(rowOf(name)).getByRole("button", { name: "Delete" }));
  const dialog = screen.getByRole("alertdialog");
  expect(
    within(dialog).getByText(`${name} is removed from its tasks. The tasks are kept.`),
  ).toBeInTheDocument();
  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  expect(writes).toHaveLength(0);
  await user.click(within(rowOf(name)).getByRole("button", { name: "Delete" }));
  await user.click(
    within(screen.getByRole("alertdialog")).getByRole("button", { name: "Delete milestone" }),
  );
  await waitFor(() => expect(writes).toContainEqual({ method: "DELETE", id, body: null }));
  await waitFor(() => expect(screen.queryByRole("link", { name })).not.toBeInTheDocument());
});
