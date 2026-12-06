import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test } from "vitest";
import { toast } from "../../components/Toast";
import { server } from "../../test/server";
import { failWith500, projects, seedLabels, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { taskIdText } from "../../test/taskId";

// Undo toasts outlive the page that raised them.
afterEach(() => toast.clear());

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

function box(displayId: string) {
  return screen.getByRole("checkbox", { name: `Select ${displayId}` });
}

test("xTicksTheCurrentRowAndEscClearsTheSet", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("jx");
  await user.keyboard("jx");
  expect(box("MOD-1")).toBeChecked();
  expect(box("MOD-2")).toBeChecked();
  expect(box("MOD-3")).not.toBeChecked();
  expect(await screen.findByRole("toolbar", { name: "Bulk edit" })).toHaveTextContent("2 selected");

  await user.keyboard("{Escape}");
  expect(box("MOD-1")).not.toBeChecked();
  expect(screen.queryByRole("toolbar", { name: "Bulk edit" })).toBeNull();
});

test("oneTickedRowShowsNoBarAndKeysStayOnTheCurrentRow", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("jx");
  await user.keyboard("j");
  expect(screen.queryByRole("toolbar", { name: "Bulk edit" })).toBeNull();
  await user.keyboard("p1");
  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { priority: "P1" } }]),
  );
});

test("shiftClickTicksARange", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.click(box("MOD-1"));
  await user.keyboard("{Shift>}");
  await user.click(box("MOD-3"));
  await user.keyboard("{/Shift}");

  expect(box("MOD-2")).toBeChecked();
  expect(box("MOD-3")).toBeChecked();
  expect(screen.getByRole("toolbar", { name: "Bulk edit" })).toHaveTextContent("3 selected");
});

test("shiftClickOnARowTicksARangeWithoutOpeningIt", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();

  await user.click(box("MOD-1"));
  await user.keyboard("{Shift>}");
  await user.click(row("MOD-2"));
  await user.keyboard("{/Shift}");

  expect(box("MOD-2")).toBeChecked();
  expect(router.state.location.pathname).toBe("/p/MOD");
});

test("pKeyChangesPriorityOfEveryTickedTask", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  await user.keyboard("p");
  expect(await screen.findByRole("listbox", { name: "Priority" })).toBeInTheDocument();
  await user.keyboard("3");

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes).toEqual([
    { method: "PATCH", id: "MOD-1", body: { priority: "P3" } },
    { method: "PATCH", id: "MOD-2", body: { priority: "P3" } },
  ]);
  // Still ticked, so the next change can follow.
  expect(box("MOD-1")).toBeChecked();
  expect(await screen.findByText("Updated 2 tasks")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Undo" })).toBeInTheDocument();
});

test("barButtonChangesStatusOfEveryTickedTask", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  const bar = screen.getByRole("toolbar", { name: "Bulk edit" });
  await user.click(within(bar).getByRole("button", { name: "Status" }));
  const list = await screen.findByRole("listbox", { name: "Status" });
  await user.click(within(list).getByRole("option", { name: "Done" }));

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes).toEqual([
    { method: "PATCH", id: "MOD-1", body: { status: "Done" } },
    { method: "PATCH", id: "MOD-2", body: { status: "Done" } },
  ]);
});

test("labelsAreAddedWithoutDroppingTheOthers", async () => {
  seedLabels();
  const user = userEvent.setup();
  const first = tasks.find((task) => task.display_id === "MOD-1");
  if (first) first.labels = [{ id: "l-1", name: "needs design", color: "#cccccc" }];
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  await user.keyboard("l");
  const input = await screen.findByRole("combobox", { name: "Filter labels" });
  await user.type(input, "bug{Enter}");

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes).toEqual([
    { method: "PATCH", id: "MOD-1", body: { labels: ["needs design", "bug"] } },
    { method: "PATCH", id: "MOD-2", body: { labels: ["bug"] } },
  ]);
});

test("labelsAreRemovedOnlyFromTasksThatHaveThem", async () => {
  seedLabels();
  const user = userEvent.setup();
  const first = tasks.find((task) => task.display_id === "MOD-1");
  if (first) first.labels = [{ id: "l-0", name: "bug", color: "#d73a4a" }];
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  await user.keyboard("l");
  await user.click(await screen.findByRole("button", { name: "Remove from all" }));
  const labels = await screen.findByRole("listbox", { name: "Labels" });
  await user.click(within(labels).getByRole("option", { name: /bug/ }));

  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { labels: [] } }]);
});

test("aFailureNamesTheTaskAndKeepsTheOthers", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  server.use(failWith500("patch", "*/api/v1/tasks/MOD-2", { once: true }));
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  await user.keyboard("p3");

  expect(
    await screen.findByText(/Could not update 1 of 2 tasks: MOD-2 \(database is locked\)/),
  ).toBeInTheDocument();
  expect(writes.some((write) => write.id === "MOD-1")).toBe(true);
});

test("undoAfterABulkChangeWritesEveryOldValueBack", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-2"));
  await user.click(box("MOD-3"));
  // Copied now: the mock server edits the task objects in place.
  const before = ["MOD-2", "MOD-3"].map((id) => ({
    id,
    priority: tasks.find((task) => task.display_id === id)?.priority ?? null,
  }));

  await user.keyboard("p1");
  await user.click(await screen.findByRole("button", { name: "Undo" }));

  await waitFor(() => expect(writes).toHaveLength(4));
  for (const task of before) {
    const write = writes.slice(2).find((candidate) => candidate.id === task.id);
    // A task that had no priority goes back to none.
    const old = task.priority === null ? { clear_priority: true } : { priority: task.priority };
    expect(write?.body).toMatchObject({ ...old, expected_updated_at: expect.any(String) });
  }
});

test("undoAfterAddingALabelRemovesItOnlyFromTheTasksThatGotIt", async () => {
  seedLabels();
  const user = userEvent.setup();
  const first = tasks.find((task) => task.display_id === "MOD-1");
  if (first) first.labels = [{ id: "l-0", name: "bug", color: "#d73a4a" }];
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  await user.keyboard("l");
  const input = await screen.findByRole("combobox", { name: "Filter labels" });
  await user.type(input, "bug{Enter}");
  await waitFor(() => expect(writes).toHaveLength(1));
  await user.click(await screen.findByRole("button", { name: "Undo" }));

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toMatchObject({
    id: "MOD-2",
    body: { labels: [], expected_updated_at: expect.any(String) },
  });
});

test("undoAfterRemovingALabelPutsItBackOnTheTasksThatLostIt", async () => {
  seedLabels();
  const user = userEvent.setup();
  const first = tasks.find((task) => task.display_id === "MOD-1");
  if (first) first.labels = [{ id: "l-0", name: "bug", color: "#d73a4a" }];
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));

  await user.keyboard("l");
  await user.click(await screen.findByRole("button", { name: "Remove from all" }));
  const labels = await screen.findByRole("listbox", { name: "Labels" });
  await user.click(within(labels).getByRole("option", { name: /bug/ }));
  await waitFor(() => expect(writes).toHaveLength(1));
  await user.click(await screen.findByRole("button", { name: "Undo" }));

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toMatchObject({
    id: "MOD-1",
    body: { labels: ["bug"], expected_updated_at: expect.any(String) },
  });
});

test("undoNamesTheTaskThatCouldNotBeWrittenBack", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  await user.click(box("MOD-1"));
  await user.click(box("MOD-2"));
  await user.keyboard("p3");
  const undo = await screen.findByRole("button", { name: "Undo" });
  server.use(failWith500("patch", "*/api/v1/tasks/MOD-2", { once: true }));

  await user.click(undo);

  expect(
    await screen.findByText(/Could not undo 1 of 2 tasks: MOD-2 \(database is locked\)/),
  ).toBeInTheDocument();
});

test("startAgentsInTheBarOpensTheDialogForTheTickedTasks", async () => {
  const user = userEvent.setup();
  projects[0]!.repo_path = "/src/mod";
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("jx");
  await user.keyboard("jx");
  await user.click(await screen.findByRole("button", { name: "Start agents" }));

  expect(
    await screen.findByRole("dialog", { name: "Start agents on 2 tasks" }),
  ).toBeInTheDocument();
});

test("shiftAWithTwoTickedRowsStartsAgentsOnTheSet", async () => {
  const user = userEvent.setup();
  projects[0]!.repo_path = "/src/mod";
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("jx");
  await user.keyboard("jx");
  await user.keyboard("{Shift>}A{/Shift}");

  expect(
    await screen.findByRole("dialog", { name: "Start agents on 2 tasks" }),
  ).toBeInTheDocument();
});
