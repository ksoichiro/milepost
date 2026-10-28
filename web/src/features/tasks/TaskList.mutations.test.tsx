import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { markNetworkError, markNetworkOk } from "../../lib/online";
import { tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";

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

function selectedIds() {
  // The popover's own options are not rows.
  return within(screen.getByRole("listbox", { name: "Tasks" }))
    .getAllByRole("option")
    .filter((candidate) => candidate.getAttribute("aria-selected") === "true")
    .map((candidate) => candidate.firstElementChild?.textContent);
}

function rowIdsIn(groupName: string) {
  return within(screen.getByRole("group", { name: groupName }))
    .getAllByRole("option")
    .map((candidate) => candidate.firstElementChild?.textContent);
}

test("pKeyOpensPriorityPopoverForSelectedRow", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("jp");

  expect(await screen.findByRole("listbox", { name: "Priority" })).toBeInTheDocument();
  expect(document.body).toHaveAttribute("data-popover-open");
  // The popover owns the keys: a "j" inside it does not move the selection.
  await user.keyboard("j");
  expect(selectedIds()).toEqual(["MOD-1"]);

  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("listbox", { name: "Priority" })).toBeNull());
  expect(document.body).not.toHaveAttribute("data-popover-open");
  expect(writes).toEqual([]);
});

test("changingPriorityMovesRowAndKeepsSelection", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-2"));
  expect(rowIdsIn("P2")).toEqual(["MOD-2"]);

  await user.keyboard("p0");

  await waitFor(() => expect(rowIdsIn("P0")).toEqual(["MOD-1", "MOD-2"]));
  expect(selectedIds()).toEqual(["MOD-2"]);
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { priority: "P0" } }]);
});

test("clearingPriorityWithBackspaceSendsClearPriority", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-1"));

  await user.keyboard("p{Backspace}");

  await waitFor(() => expect(rowIdsIn("No priority")).toEqual(["MOD-1", "MOD-3"]));
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { clear_priority: true } }]);
  expect(selectedIds()).toEqual(["MOD-1"]);
});

test("markingDoneWithFinishedHiddenSelectsNextRow", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-2"));

  // The status popover starts on the current status; "d" jumps to Done.
  await user.keyboard("sd{Enter}");

  await waitFor(() => expect(screen.queryByText("MOD-2")).toBeNull());
  expect(selectedIds()).toEqual(["MOD-3"]);
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { status: "Done" } }]);
});

test("altArrowMovesWithinGroupOnly", async () => {
  const user = userEvent.setup();
  // MOD-2 and MOD-3 share the P2 group; MOD-1 is alone in P0.
  const changelog = tasks.find((task) => task.display_id === "MOD-3");
  if (changelog) changelog.priority = "P2";
  renderApp("/p/MOD");
  await waitForRows();

  // Alone in its group: nothing to move past, even though MOD-2 follows it in
  // the flat list.
  await user.click(row("MOD-1"));
  await user.keyboard("{Alt>}{ArrowDown}{/Alt}");
  await user.keyboard("{Alt>}{Shift>}{ArrowDown}{/Shift}{/Alt}");
  expect(writes).toEqual([]);

  await user.click(row("MOD-3"));
  await user.keyboard("{Alt>}{ArrowDown}{/Alt}");
  expect(writes).toEqual([]);
  await user.keyboard("{Alt>}{ArrowUp}{/Alt}");
  await waitFor(() => expect(rowIdsIn("P2")).toEqual(["MOD-3", "MOD-2"]));
  expect(writes).toEqual([{ method: "POST", id: "MOD-3", body: { before: "MOD-2" } }]);
  expect(selectedIds()).toEqual(["MOD-3"]);

  // Now MOD-2 is last in the group: down and bottom do nothing, top and up act.
  await user.click(row("MOD-2"));
  await user.keyboard("{Alt>}{ArrowDown}{/Alt}");
  await user.keyboard("{Alt>}{Shift>}{ArrowDown}{/Shift}{/Alt}");
  expect(writes).toHaveLength(1);
  await user.keyboard("{Alt>}{Shift>}{ArrowUp}{/Shift}{/Alt}");
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toEqual({ method: "POST", id: "MOD-2", body: { position: "top" } });
});

test("inlineTitleEnterSavesEscapeCancelsWithTheDetailOpen", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-1");
  await waitForRows();
  await waitFor(() => expect(selectedIds()).toEqual(["MOD-1"]));

  // With the detail open, e goes to the detail's title; a double click on
  // the row's title still edits in place.
  await user.dblClick(within(row("MOD-1")).getByText("Add the ore generation config"));
  const input = await screen.findByRole("textbox", { name: "Title" });
  expect(input).toHaveFocus();
  await user.keyboard("Renamed task{Enter}");

  await waitFor(() => expect(within(row("MOD-1")).getByText("Renamed task")).toBeInTheDocument());
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { title: "Renamed task" } }]);
  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();

  await user.dblClick(within(row("MOD-1")).getByText("Renamed task"));
  await screen.findByRole("textbox", { name: "Title" });
  await user.keyboard("Discarded{Escape}");

  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
  expect(within(row("MOD-1")).getByText("Renamed task")).toBeInTheDocument();
  expect(writes).toHaveLength(1);
  // Escape ended the edit only; it did not also close the detail.
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
});

test("emptyTitleIsNotSaved", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-1"));

  await user.keyboard("e");
  await user.keyboard("{Backspace}{Enter}");

  expect(writes).toEqual([]);
  expect(within(row("MOD-1")).getByText("Add the ore generation config")).toBeInTheDocument();
});

test("doubleClickOnTheTitleStartsEditing", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();

  await user.dblClick(within(row("MOD-2")).getByText("Fix the crafting recipe for the hammer"));

  expect(await screen.findByRole("textbox", { name: "Title" })).toHaveFocus();
  expect(router.state.location.pathname).toBe("/p/MOD");
});

test("clickingTheChipOpensItsPopover", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.click(within(row("MOD-2")).getByRole("button", { name: "Priority P2" }));

  expect(await screen.findByRole("listbox", { name: "Priority" })).toBeInTheDocument();
  expect(selectedIds()).toEqual(["MOD-2"]);
});

test("blurSavesTheTitle", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-1"));

  await user.keyboard("e");
  await user.keyboard("Saved by blur");
  await user.click(document.body);

  await waitFor(() => expect(within(row("MOD-1")).getByText("Saved by blur")).toBeInTheDocument());
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { title: "Saved by blur" } }]);
});

test("enterThatConfirmsAnImeConversionKeepsEditing", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-1"));

  await user.keyboard("e");
  const input = await screen.findByRole("textbox", { name: "Title" });
  await user.clear(input);
  await user.keyboard("日本語");
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });

  expect(screen.getByRole("textbox", { name: "Title" })).toHaveFocus();
  expect(writes).toEqual([]);

  await user.keyboard("{Enter}");
  await waitFor(() => expect(within(row("MOD-1")).getByText("日本語")).toBeInTheDocument());
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { title: "日本語" } }]);
});

test("cCreatesAtTopOfSelectedGroupWithGroupValue", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-2"));
  await user.keyboard("p1");
  await waitFor(() => expect(rowIdsIn("P1")).toEqual(["MOD-2"]));
  writes.length = 0;

  await user.keyboard("c");
  const input = await screen.findByRole("textbox", { name: "New task in P1" });
  expect(input).toHaveFocus();
  // Only one row may be open, and its keys are typed, not run as shortcuts.
  await user.keyboard("c");
  expect(screen.getAllByRole("textbox", { name: /New task in/ })).toHaveLength(1);
  expect(input).toHaveValue("c");
  await user.clear(input);
  await user.keyboard("Brand new{Enter}");

  await waitFor(() => expect(rowIdsIn("P1")).toEqual(["MOD-5", "MOD-2"]));
  expect(writes).toEqual([
    { method: "POST", id: "MOD", body: { title: "Brand new", position: "top", priority: "P1" } },
  ]);
  expect(screen.queryByRole("textbox", { name: /New task in/ })).toBeNull();
  await waitFor(() => expect(selectedIds()).toEqual(["MOD-5"]));
  // Selected, not opened.
  expect(router.state.location.pathname).toBe("/p/MOD");
});

test("cWithNoSelectionUsesFirstVisibleGroup", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  expect(selectedIds()).toEqual([]);

  await user.keyboard("c");
  await screen.findByRole("textbox", { name: "New task in P0" });
  await user.keyboard("First group{Enter}");

  await waitFor(() => expect(rowIdsIn("P0")).toEqual(["MOD-5", "MOD-1"]));
  expect(writes).toEqual([
    { method: "POST", id: "MOD", body: { title: "First group", position: "top", priority: "P0" } },
  ]);
});

test("groupHeaderPlusOpensTheRowInThatGroup", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.click(screen.getByRole("button", { name: "Add task to No priority" }));
  await screen.findByRole("textbox", { name: "New task in No priority" });
  await user.keyboard("Unprioritized{Enter}");

  await waitFor(() => expect(rowIdsIn("No priority")).toEqual(["MOD-5", "MOD-3"]));
  // No priority means the field is left out of the request.
  expect(writes).toEqual([
    { method: "POST", id: "MOD", body: { title: "Unprioritized", position: "top" } },
  ]);
});

test("rankMovesAreIgnoredWhenOffline", async () => {
  const user = userEvent.setup();
  const changelog = tasks.find((task) => task.display_id === "MOD-3");
  if (changelog) changelog.priority = "P2";
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(row("MOD-3"));
  writes.length = 0;

  markNetworkError();
  try {
    await user.keyboard("{Alt>}{ArrowUp}{/Alt}");
    await user.keyboard("{Alt>}{Shift>}{ArrowUp}{/Shift}{/Alt}");
    expect(writes).toEqual([]);
    // Ignored outright, not attempted and toasted.
    expect(screen.queryByText("You are offline")).toBeNull();
  } finally {
    markNetworkOk();
  }
});
