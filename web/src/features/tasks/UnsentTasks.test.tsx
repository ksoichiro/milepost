import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { beforeEach, expect, test, vi } from "vitest";
import { enqueue, getEntries, resetMirrorForTests, updateEntry } from "../../offline/queue";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const createUrl = "*/api/v1/projects/:prefix/tasks";

// The app tries to send the queue when it starts; the server is out of reach
// until a test says otherwise.
beforeEach(() => {
  server.use(http.post(createUrl, () => HttpResponse.error()));
});

function queueTask(title: string, prefix = "MOD") {
  return enqueue({ kind: "create", prefix, input: { title } });
}

const unsent = () => screen.findByRole("list", { name: "Unsent tasks" });

test("showsAWaitingAndAFailedTaskAboveTheListWithoutCountingThem", async () => {
  await queueTask("Idea in a tunnel");
  const refused = await queueTask("Refused idea");
  await updateEntry(refused.seq, { state: "failed", error: "title is too long" });
  renderApp("/p/MOD");

  const list = await unsent();
  expect(within(list).getByRole("button", { name: "Not sent: Idea in a tunnel" })).toBeVisible();
  expect(within(list).getByRole("button", { name: "Failed: Refused idea" })).toBeVisible();

  const tasks = await screen.findByRole("listbox", { name: "Tasks" });
  const rows = await within(tasks).findAllByRole("option");
  expect(within(tasks).queryByText("Idea in a tunnel")).toBeNull();
  expect(screen.getByTestId("task-count")).toHaveTextContent(`${rows.length} tasks`);
});

test("showsOnlyTheTasksOfItsOwnProject", async () => {
  await queueTask("Mine");
  await queueTask("Elsewhere", "TOYS");
  renderApp("/p/MOD");

  expect(within(await unsent()).getAllByRole("button")).toHaveLength(1);
  expect(screen.queryByText("Elsewhere")).toBeNull();
});

test("staysOnScreenWithAFilterThatMatchesNothing", async () => {
  server.use(
    http.get("*/api/v1/tasks", () => HttpResponse.json({ items: [], next_cursor: "", total: 0 })),
  );
  await queueTask("Idea");
  renderApp("/p/MOD?q=label%3Anothing");

  expect(await screen.findByText("No tasks match this filter.")).toBeVisible();
  expect(within(await unsent()).getByText("Idea")).toBeVisible();
});

test("replacesTheNoTasksMessageOfAnEmptyProject", async () => {
  server.use(
    http.get("*/api/v1/tasks", () => HttpResponse.json({ items: [], next_cursor: "", total: 0 })),
  );
  await queueTask("First idea");
  renderApp("/p/MOD");

  expect(within(await unsent()).getByText("First idea")).toBeVisible();
  await screen.findByRole("listbox", { name: "Tasks" });
  expect(screen.queryByText("No tasks yet.")).toBeNull();
});

test("isReadBackFromTheDeviceAfterAReload", async () => {
  await queueTask("Idea");
  resetMirrorForTests();
  renderApp("/p/MOD");

  expect(within(await unsent()).getByText("Idea")).toBeVisible();
});

test("showsATaskCreatedInTheListAtOnceAndTheRealOneAfterSending", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await within(await screen.findByRole("listbox", { name: "Tasks" })).findAllByRole("option");

  await user.keyboard("c");
  await user.type(await screen.findByRole("textbox", { name: /^New task in / }), "Idea{Enter}");
  expect(await screen.findByRole("button", { name: "Not sent: Idea" })).toBeVisible();

  server.resetHandlers();
  window.dispatchEvent(new Event("online"));

  await waitFor(() => expect(screen.queryByRole("list", { name: "Unsent tasks" })).toBeNull());
  const tasks = screen.getByRole("listbox", { name: "Tasks" });
  expect(await within(tasks).findAllByText("Idea")).toHaveLength(1);
});

test("opensTheQueueWhereDiscardingRemovesTheRow", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  await queueTask("Keep");
  await queueTask("Drop");
  const user = userEvent.setup();
  renderApp("/p/MOD");

  await user.click(await screen.findByRole("button", { name: "Not sent: Drop" }));
  const dialog = await screen.findByRole("dialog", { name: "Queued changes" });
  const item = within(dialog).getByText('New task "Drop"').closest("li")!;
  await user.click(within(item).getByRole("button", { name: "Discard" }));
  confirm.mockRestore();

  await waitFor(() => expect(getEntries()).toHaveLength(1));
  // The panel stays for the entries that are left.
  await user.click(within(dialog).getByRole("button", { name: "Close" }));
  expect(within(await unsent()).getAllByRole("button")).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "Not sent: Drop" })).toBeNull();
});

test("thePanelDoesNotOpenByItselfForALaterTask", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  await queueTask("Drop");
  const user = userEvent.setup();
  renderApp("/p/MOD");

  await user.click(await screen.findByRole("button", { name: "Not sent: Drop" }));
  await user.click(
    within(await screen.findByRole("dialog")).getByRole("button", { name: "Discard" }),
  );
  confirm.mockRestore();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  await queueTask("Next");
  expect(await screen.findByRole("button", { name: "Not sent: Next" })).toBeVisible();
  expect(screen.queryByRole("dialog")).toBeNull();
});
