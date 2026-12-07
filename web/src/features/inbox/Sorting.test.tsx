import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { inboxSortOf, inboxSorts, projects, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { taskIdText } from "../../test/taskId";

// MOD is the inbox, and TOYS is a project its tasks can be sorted into.
function inboxWithToys() {
  const mod = projects.find((project) => project.prefix === "MOD");
  const task = tasks.find((candidate) => candidate.display_id === "MOD-1");
  if (!mod || !task) throw new Error("fixtures changed");
  mod.inbox = true;
  const toys = {
    ...structuredClone(mod),
    id: "01PROJTOYS",
    prefix: "TOYS",
    name: "Toys",
    inbox: false,
  };
  toys.next_task_number = 1;
  projects.push(toys);
  return task;
}

async function row(id: string) {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  const cell = await within(list).findByText(taskIdText(id));
  const option = cell.closest<HTMLElement>('[role="option"]');
  if (!option) throw new Error(`no row for ${id}`);
  return option;
}

test("sortsAnInboxTaskFromItsRow", async () => {
  inboxWithToys();
  const user = userEvent.setup();
  renderApp("/p/MOD");

  await user.click(within(await row("MOD-1")).getByRole("button", { name: "Sort MOD-1" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "POST", id: "MOD-1/inbox-sorts", body: null }),
  );
  expect(
    await within(await row("MOD-1")).findByRole("img", { name: "Sort running" }),
  ).toBeInTheDocument();
  expect(within(await row("MOD-1")).getByRole("button", { name: "Sort MOD-1" })).toBeDisabled();
});

test("movesToACandidateFromTheRow", async () => {
  const task = inboxWithToys();
  inboxSorts.push(
    inboxSortOf(task.id, { candidates: [{ project: "TOYS", reason: "about toys" }] }),
  );
  const user = userEvent.setup();
  renderApp("/p/MOD");

  const button = await within(await row("MOD-1")).findByRole("button", {
    name: "Move MOD-1 to TOYS",
  });
  expect(button).toHaveAttribute("title", "about toys");
  await user.click(button);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/project",
      body: { project: "TOYS" },
    }),
  );
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await waitFor(() =>
    expect(within(list).queryByText(taskIdText("MOD-1"))).not.toBeInTheDocument(),
  );
});

test("showsAFailedSort", async () => {
  const task = inboxWithToys();
  inboxSorts.push(inboxSortOf(task.id, { state: "failed", error_detail: "Took longer than 5m." }));
  renderApp("/p/MOD");

  const mark = await within(await row("MOD-1")).findByRole("img", { name: "Sort failed" });
  expect(mark).toHaveAttribute("title", "Sort failed: Took longer than 5m.");
  // Retrying is the same Sort button.
  expect(within(await row("MOD-1")).getByRole("button", { name: "Sort MOD-1" })).toBeEnabled();
});

test("offersNoChoiceForASortWhoseTaskLeftTheInbox", async () => {
  const task = inboxWithToys();
  inboxSorts.push(
    inboxSortOf(task.id, { outcome: "discarded", candidates: [{ project: "TOYS", reason: "x" }] }),
  );
  renderApp("/p/MOD");

  await row("MOD-1");
  expect(screen.queryByRole("button", { name: "Move MOD-1 to TOYS" })).not.toBeInTheDocument();
});

test("rowsOutsideTheInboxHaveNoSortControls", async () => {
  renderApp("/p/MOD");

  await row("MOD-1");
  expect(screen.queryByRole("button", { name: "Sort MOD-1" })).not.toBeInTheDocument();
});

test("detailOffersTheCandidatesAboveTheComments", async () => {
  const task = inboxWithToys();
  inboxSorts.push(
    inboxSortOf(task.id, { candidates: [{ project: "TOYS", reason: "about toys" }] }),
  );
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-1");

  // The panel renders before the sort result arrives, so wait on its content.
  const panel = await screen.findByRole("region", { name: "Sort" });
  await waitFor(() => expect(panel).toHaveTextContent("about toys"));
  expect(within(panel).getByRole("button", { name: /Sort again/ })).toBeEnabled();
  await user.click(within(panel).getByRole("button", { name: "Move to TOYS" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/project",
      body: { project: "TOYS" },
    }),
  );
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/TOYS/tasks/TOYS-1"));
});

test("settingsToggleMoveAutomatically", async () => {
  inboxWithToys();
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByRole("checkbox", { name: "Move automatically" });
  expect(box).toBeChecked();
  expect(
    screen.getByText(/links are not read: list the tools in \[sort\] read_tools/),
  ).toBeInTheDocument();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { inbox_auto_move: false } }),
  );
});

test("settingsToggleSortAutomatically", async () => {
  inboxWithToys();
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByRole("checkbox", { name: "Sort automatically" });
  expect(box).toBeChecked();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { inbox_auto_sort: false } }),
  );
});

test("aSortThatMovedItsTaskRefreshesTheInbox", async () => {
  const task = inboxWithToys();
  inboxSorts.push(inboxSortOf(task.id, { state: "running", decision: "", outcome: "" }));
  const { queryClient } = renderApp("/p/MOD");

  await within(await row("MOD-1")).findByRole("img", { name: "Sort running" });
  // The server moved the task out; the inbox's list no longer has its sort.
  const toys = projects.find((project) => project.prefix === "TOYS");
  Object.assign(task, { project_id: toys?.id, prefix: "TOYS", number: 1, display_id: "TOYS-1" });
  await queryClient.invalidateQueries({ queryKey: ["projects", "MOD", "inbox-sorts"] });

  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await waitFor(() =>
    expect(within(list).queryByText(taskIdText("MOD-1"))).not.toBeInTheDocument(),
  );
});
