import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { writes } from "../../test/handlers";
import { renderApp } from "../../test/render";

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
  await user.selectOptions(within(picker).getByLabelText("Move tasks to"), "In Progress");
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
  await user.selectOptions(screen.getByLabelText("Status category"), "in_progress");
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
