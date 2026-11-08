import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { toast } from "../../components/Toast";
import { markNetworkError, markNetworkOk } from "../../lib/online";
import { projects } from "../../test/handlers";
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

function selectedRow() {
  const selected = screen
    .getAllByRole("option")
    .filter((candidate) => candidate.getAttribute("aria-selected") === "true");
  return selected.map((candidate) => candidate.firstElementChild?.textContent);
}

test("jMovesAcrossGroups", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  expect(selectedRow()).toEqual([]);

  // Priority groups: P0 holds MOD-1, P2 holds MOD-2, No priority holds MOD-3.
  await user.keyboard("j");
  expect(selectedRow()).toEqual(["MOD-1"]);
  await user.keyboard("j");
  expect(selectedRow()).toEqual(["MOD-2"]);
  await user.keyboard("{ArrowDown}j");
  expect(selectedRow()).toEqual(["MOD-3"]);
  await user.keyboard("k");
  expect(selectedRow()).toEqual(["MOD-2"]);
  await user.keyboard("{ArrowUp}");
  expect(selectedRow()).toEqual(["MOD-1"]);
});

test("enterNavigatesToTaskRoute", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD?group=status");
  await waitForRows();

  // Status groups: Backlog holds MOD-3 first.
  await user.keyboard("j{Enter}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-3"));
  expect(router.state.location.search).toMatchObject({ group: "status" });
  expect(await screen.findByRole("region", { name: "Task MOD-3" })).toBeInTheDocument();
});

test("enterOnAFocusedRowOpensItOnce", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();

  await user.click(row("MOD-2"));
  await user.keyboard("{Enter}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
  // The row and the list scope both know Enter; only one navigation happens.
  expect(router.history.length).toBe(2);
});

test("jWithTheDetailOpenSwitchesTheDetail", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-1");
  await screen.findByRole("region", { name: "Task MOD-1" });
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-1"]));

  await user.keyboard("j");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
  expect(selectedRow()).toEqual(["MOD-2"]);
});

test("doubleClickOutsideTheTitleOpensTheDetail", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();

  await user.dblClick(within(row("MOD-2")).getByText("MOD-2"));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
  expect(selectedRow()).toEqual(["MOD-2"]);
});

test("enterWithTheDetailOpenFocusesTheDescription", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("j{Enter}");
  const detail = await screen.findByRole("region", { name: "Task MOD-1" });
  // The description opens as a preview, and the first Enter only opens, so
  // j/k keep browsing.
  await within(detail).findByRole("button", { name: "Edit" });
  expect(within(detail).queryByRole("textbox", { name: "Body" })).toBeNull();

  await user.keyboard("{Enter}");

  const body = await within(detail).findByRole("textbox", { name: "Body" });
  expect(body).toHaveFocus();
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  // The caret lands after the text, ready to add to it.
  const text = (body as HTMLTextAreaElement).value;
  expect((body as HTMLTextAreaElement).selectionStart).toBe(text.length);
});

test("eWithTheDetailOpenFocusesTheDetailTitle", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/tasks/MOD-1");
  const detail = await screen.findByRole("region", { name: "Task MOD-1" });
  const title = await within(detail).findByRole("textbox", { name: "Task title" });
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-1"]));

  await user.keyboard("e");

  expect(title).toHaveFocus();
  // The row is not turned into an input as well.
  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
});

test("rWithTheDetailOpenFocusesTheCommentBox", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/tasks/MOD-1");
  const detail = await screen.findByRole("region", { name: "Task MOD-1" });
  const comment = await within(detail).findByRole("textbox", { name: "Comment" });

  await user.keyboard("r");

  expect(comment).toHaveFocus();
  // The key that moved the focus is not typed into the box.
  expect(comment).toHaveValue("");
});

test("selectionFollowsHistory", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-1");
  await screen.findByRole("region", { name: "Task MOD-1" });
  await waitForRows();

  await user.click(row("MOD-3"));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-3"));
  expect(selectedRow()).toEqual(["MOD-3"]);

  router.history.back();
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-1"]));
});

test("escapeClosesTheDetailKeepingTheSearch", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-2?group=status");
  await screen.findByRole("region", { name: "Task MOD-2" });
  // The detail pane renders before the list's data; wait for the row.
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-2"]));

  await user.keyboard("{Escape}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ group: "status" });
  // The task that was open stays selected.
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-2"]));
});

test("gpThenGsChangesGroupParam", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD?group=milestone");
  await waitForRows();

  await user.keyboard("gp");
  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("group"));
  expect(screen.getByRole("button", { name: "Priority" })).toHaveAttribute("aria-pressed", "true");

  await user.keyboard("gs");
  await waitFor(() => expect(router.state.location.search).toMatchObject({ group: "status" }));

  await user.keyboard("gm");
  await waitFor(() => expect(router.state.location.search).toMatchObject({ group: "milestone" }));
});

test("hTogglesDone", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  expect(screen.queryByText("MOD-4")).not.toBeInTheDocument();

  await user.keyboard("h");
  await waitFor(() => expect(router.state.location.search).toMatchObject({ done: true }));
  expect(await screen.findByText("MOD-4")).toBeInTheDocument();

  await user.keyboard("h");
  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("done"));
});

test("slashFocusesFilter", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const filter = screen.getByRole("searchbox", { name: "Filter" });

  await user.keyboard("/");
  expect(filter).toHaveFocus();
  // The slash itself is not typed into the field.
  expect(filter).toHaveValue("");

  // Inside the field keys are text, and Escape leaves it.
  await user.keyboard("j");
  expect(filter).toHaveValue("j");
  expect(selectedRow()).toEqual([]);
  await user.keyboard("{Escape}");
  expect(filter).not.toHaveFocus();
});

test("yCopiesDisplayId", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText");
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("jjy");

  await waitFor(() => expect(writeText).toHaveBeenCalledWith("MOD-2"));
  expect(await screen.findByText("Copied")).toBeInTheDocument();
});

test("questionMarkOpensTheShortcutOverlay", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("?");
  const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
  expect(within(dialog).getByText("Toggle “show finished”.")).toBeInTheDocument();
  // List keys are off while the overlay is up, and its Escape only closes it.
  await user.keyboard("j{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(selectedRow()).toEqual([]);
});

test("overlayListsAgentKeys", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("?");
  const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
  expect(within(dialog).getByText(/switch between the Detail and Agent tabs/)).toBeInTheDocument();
  expect(within(dialog).getByText(/Start an agent session/)).toBeInTheDocument();
  expect(within(dialog).getByText(/switch between the Detail and Ask tabs/)).toBeInTheDocument();
});

test("shiftQOpensTheNewChatForm", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/milestones");
  await screen.findByRole("list", { name: "Open milestones" });

  await user.keyboard("{Shift>}Q{/Shift}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
  expect(router.state.location.search).toEqual({ new: true });
});

test("shiftQIsTextInsideAField", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const filter = screen.getByRole("searchbox", { name: "Filter" });

  await user.click(filter);
  await user.keyboard("{Shift>}Q{/Shift}");

  expect(filter).toHaveValue("Q");
  expect(router.state.location.pathname).toBe("/p/MOD");
});

test("shiftQNeedsAProject", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });

  await user.keyboard("{Shift>}Q{/Shift}");

  expect(router.state.location.pathname).toBe("/preferences");
});

test("overlayListsTheAskKey", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("?");
  const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
  expect(within(dialog).getByText(/Ask about the current project/)).toBeInTheDocument();
});

test("shiftAOpensTheSelectedTaskAgentDialog", async () => {
  const user = userEvent.setup();
  projects[0]!.repo_path = "/src/mod";
  renderApp("/p/MOD");
  await waitForRows();
  await user.keyboard("j");
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-1"]));
  await user.keyboard("{Shift>}A{/Shift}");
  expect(await screen.findByRole("dialog", { name: "Start MOD-1 agent" })).toBeInTheDocument();
});

test("offlineShiftAExplainsWhyTheAgentCannotStart", async () => {
  const user = userEvent.setup();
  const info = vi.spyOn(toast, "info");
  projects[0]!.repo_path = "/src/mod";
  renderApp("/p/MOD");
  await waitForRows();
  await user.keyboard("j");
  await waitFor(() => expect(selectedRow()).toEqual(["MOD-1"]));
  markNetworkError();
  try {
    await user.keyboard("{Shift>}A{/Shift}");
    expect(info).toHaveBeenCalledWith("You are offline");
    expect(screen.queryByRole("dialog", { name: "Start MOD-1 agent" })).toBeNull();
  } finally {
    markNetworkOk();
  }
});
