import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
import { formatDateTime } from "../../lib/dateTime";
import { schedules, seedSchedules, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { selectOption } from "../../test/select";

beforeEach(seedSchedules);

async function list() {
  return screen.findByRole("list", { name: "Schedules" });
}

test("rendersTheRowsOfTheList", async () => {
  renderApp("/p/MOD/schedules");

  const row = within(await list()).getByRole("listitem");
  expect(within(row).getByRole("link", { name: "Weekly review {date}" })).toHaveAttribute(
    "href",
    "/p/MOD/tasks/MOD-90",
  );
  expect(within(row).getByText("0 9 * * 1")).toBeInTheDocument();
  const next = schedules[0]?.next_runs?.[0];
  if (!next) throw new Error("no fixture run");
  expect(row).toHaveTextContent(`Next run: ${formatDateTime(new Date(next))}`);
  expect(row).toHaveTextContent("Status: Project default");
  expect(within(row).getByRole("switch", { name: "Enabled" })).toBeChecked();
  expect(within(row).getByRole("link", { name: /Last created MOD-91/ })).toHaveAttribute(
    "href",
    "/p/MOD/tasks/MOD-91",
  );
});

test("explainsSchedulesEvenWhenTheListIsNotEmpty", async () => {
  renderApp("/p/MOD/schedules");

  expect(await screen.findByText(/creates a task from a template on a cron/)).toBeInTheDocument();
});

test("showsAHintWhenThereAreNoSchedules", async () => {
  schedules.length = 0;
  renderApp("/p/MOD/schedules");

  expect(await screen.findByText(/No schedules yet/)).toBeInTheDocument();
});

test("creatingSendsTheFormAndClearsIt", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/schedules");
  const form = await screen.findByRole("form", { name: "New schedule" });

  expect(within(form).getByText(/Use \{date\} for the date of the run/)).toBeInTheDocument();
  const submit = within(form).getByRole("button", { name: "Create schedule" });
  expect(submit).toBeDisabled();

  await user.type(within(form).getByLabelText("Title"), "Standup {{date}");
  await user.type(within(form).getByLabelText("Cron expression"), "0 9 * * 1-5");
  await selectOption(user, within(form).getByLabelText("Status of created tasks"), "Backlog");
  await user.click(within(form).getByLabelText("Skip while the previous task is open"));
  await waitFor(() => expect(submit).toBeEnabled());
  await user.click(submit);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/schedules",
      body: { title: "Standup {date}", cron: "0 9 * * 1-5", status: "Backlog", skip_if_open: true },
    }),
  );
  await waitFor(() => expect(within(form).getByLabelText("Title")).toHaveValue(""));
  expect(await screen.findByRole("link", { name: "Standup {date}" })).toBeInTheDocument();
});

test("theFormPreviewsRunsAndShowsTheServersErrorForABadExpression", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/schedules");
  const form = await screen.findByRole("form", { name: "New schedule" });
  const cron = within(form).getByLabelText("Cron expression");

  await user.type(cron, "0 9 * * 1");
  const runs = await within(form).findByRole("list", { name: "Next runs" });
  expect(within(runs).getAllByRole("listitem")).toHaveLength(5);

  await user.clear(cron);
  await user.type(cron, "bad");
  expect(await within(form).findByRole("alert")).toHaveTextContent("cron: expected five fields");
  await user.type(within(form).getByLabelText("Title"), "x");
  expect(within(form).getByRole("button", { name: "Create schedule" })).toBeDisabled();
});

test("aTodoStatusShowsTheAutoStartHint", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/schedules");
  const form = await screen.findByRole("form", { name: "New schedule" });
  const select = within(form).getByLabelText("Status of created tasks");

  await selectOption(user, select, "Backlog");
  expect(within(form).queryByText(/Agents start on these tasks only/)).not.toBeInTheDocument();

  await selectOption(user, select, "Todo");
  expect(within(form).getByText(/auto start is on for this project/)).toBeInTheDocument();
});

test("theSwitchSendsAPatch", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/schedules");
  const row = within(await list()).getByRole("listitem");

  await user.click(within(row).getByRole("switch", { name: "Enabled" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "01SCHED0",
      body: { enabled: false },
    }),
  );
  await waitFor(() => expect(within(row).getByRole("switch")).not.toBeChecked());
  expect(row).toHaveTextContent("Next run: —");
});

test("editingSavesTheExpressionStatusAndSkipOption", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/schedules");
  const row = within(await list()).getByRole("listitem");

  await user.click(within(row).getByRole("button", { name: "Edit" }));
  const cron = within(row).getByLabelText("Cron expression");
  await user.clear(cron);
  await user.type(cron, "30 8 * * *");
  await selectOption(user, within(row).getByLabelText("Status of created tasks"), "Todo");
  await user.click(within(row).getByLabelText("Skip while the previous task is open"));
  const save = within(row).getByRole("button", { name: "Save" });
  await waitFor(() => expect(save).toBeEnabled());
  await user.click(save);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "01SCHED0",
      body: { cron: "30 8 * * *", skip_if_open: true, status: "Todo" },
    }),
  );
  await waitFor(() => expect(within(row).queryByLabelText("Cron expression")).toBeNull());
  expect(row).toHaveTextContent("Status: Todo");
});

test("deleteAsksFirstAndSaysTheTemplateGoesToo", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/schedules");
  const row = within(await list()).getByRole("listitem");

  await user.click(within(row).getByRole("button", { name: "Delete" }));
  const dialog = await screen.findByRole("alertdialog");
  expect(dialog).toHaveTextContent("template task MOD-90 is deleted too");
  expect(dialog).toHaveTextContent("already created stay");

  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  expect(writes).toEqual([]);

  await user.click(within(row).getByRole("button", { name: "Delete" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Delete schedule",
    }),
  );

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "DELETE", id: "01SCHED0", body: null }),
  );
  await waitFor(() => expect(screen.queryByRole("list", { name: "Schedules" })).toBeNull());
});
