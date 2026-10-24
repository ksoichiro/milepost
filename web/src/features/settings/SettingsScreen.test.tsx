import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { writes } from "../../test/handlers";
import { renderApp } from "../../test/render";

test("prefixChangeRequiresConfirm", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/settings");

  const input = await screen.findByLabelText("Prefix");
  await user.clear(input);
  await user.type(input, "new");
  await user.click(screen.getByRole("button", { name: "Change prefix" }));

  const dialog = await screen.findByRole("alertdialog");
  expect(dialog).toHaveTextContent("Existing IDs change: MOD-42 becomes NEW-42");
  expect(writes.filter((write) => write.method === "PATCH")).toEqual([]);

  await user.click(screen.getByRole("button", { name: "Change prefix and IDs" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { prefix: "NEW" } }),
  );
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/NEW/settings"));
});

test("cancelingThePrefixConfirmSendsNothing", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const input = await screen.findByLabelText("Prefix");
  await user.clear(input);
  await user.type(input, "NEW");
  await user.click(screen.getByRole("button", { name: "Change prefix" }));
  await user.click(await screen.findByRole("button", { name: "Cancel" }));

  expect(writes.filter((write) => write.method === "PATCH")).toEqual([]);
});

test("renameProjectAutosaves", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const name = await screen.findByLabelText("Project name");
  await user.clear(name);
  await user.type(name, "Ore mod");

  await waitFor(
    () => expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { name: "Ore mod" } }),
    {
      timeout: 3000,
    },
  );
});

test("archiveProjectConfirmsThenGoesHome", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/settings");

  await user.click(await screen.findByRole("button", { name: "Archive project" }));
  expect(writes.filter((write) => write.method === "PATCH")).toEqual([]);
  await user.click(await screen.findByRole("button", { name: "Archive" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { archived: true } }),
  );
  // "/" falls back to the first project that is still open.
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/FUDA"));
});
