import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { projects, taskAliases, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// MOD is the inbox and MOD-1 was sorted out to TOYS, where it is TOYS-1.
function sortOutModOne() {
  const mod = projects.find((project) => project.prefix === "MOD");
  const task = tasks.find((candidate) => candidate.display_id === "MOD-1");
  if (!mod || !task) throw new Error("fixtures changed");
  const toys = { ...structuredClone(mod), id: "01PROJTOYS", prefix: "TOYS", name: "Toys" };
  toys.next_task_number = 2;
  projects.push(toys);
  mod.inbox = true;
  taskAliases.set("MOD-1", task.id);
  Object.assign(task, { project_id: toys.id, prefix: "TOYS", number: 1, display_id: "TOYS-1" });
  return task;
}

async function sortedRecently() {
  return screen.findByRole("region", { name: "Sorted recently" });
}

test("listsTasksMovedOutOfTheInboxAndMovesOneBack", async () => {
  const task = sortOutModOne();
  const user = userEvent.setup();
  renderApp("/p/MOD");

  const section = await sortedRecently();
  expect(section).toHaveTextContent("MOD-1 → TOYS-1");
  expect(section).toHaveTextContent(task.title);
  expect(within(section).getByRole("link", { name: "TOYS-1 in TOYS" })).toHaveAttribute(
    "href",
    "/p/TOYS/tasks/TOYS-1",
  );

  await user.click(within(section).getByRole("button", { name: "Move TOYS-1 back to the inbox" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "TOYS-1/project",
      body: { project: "MOD" },
    }),
  );
  // Back in the inbox under a new ID, so it is no longer listed.
  await waitFor(() =>
    expect(screen.queryByRole("region", { name: "Sorted recently" })).not.toBeInTheDocument(),
  );
});

test("showsWhyAMoveBackWasRefused", async () => {
  sortOutModOne();
  server.use(
    http.post("*/api/v1/tasks/:id/project", () =>
      HttpResponse.json(
        { status: 422, detail: "TOYS-1 has an agent session; it stays in TOYS" },
        { status: 422 },
      ),
    ),
  );
  const user = userEvent.setup();
  renderApp("/p/MOD");

  const section = await sortedRecently();
  await user.click(within(section).getByRole("button", { name: "Move TOYS-1 back to the inbox" }));

  expect(await within(section).findByRole("alert")).toHaveTextContent(
    "TOYS-1 has an agent session; it stays in TOYS",
  );
});

test("isNotShownOutsideTheInbox", async () => {
  sortOutModOne();
  const mod = projects.find((project) => project.prefix === "MOD");
  if (mod) mod.inbox = false;
  renderApp("/p/MOD");

  await screen.findByRole("listbox", { name: "Tasks" });
  expect(screen.queryByRole("region", { name: "Sorted recently" })).not.toBeInTheDocument();
});
