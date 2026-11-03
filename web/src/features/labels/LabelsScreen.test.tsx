import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
import { labels, seedLabels, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";

beforeEach(seedLabels);

function rowOf(name: string): HTMLElement {
  const item = screen.getByRole("link", { name }).closest("li");
  if (!item) throw new Error(`no row for ${name}`);
  return item;
}

test("rendersLabelsWithCountsAndFilterLinks", async () => {
  renderApp("/p/MOD/labels");

  const list = await screen.findByRole("list", { name: "Labels" });
  expect(within(list).getAllByRole("listitem")).toHaveLength(2);

  const bug = rowOf("bug");
  expect(within(bug).getByText("2 open · 0 done")).toBeInTheDocument();
  expect(within(bug).getByLabelText("Description")).toHaveValue("Something is broken");
  expect(within(bug).getByRole("link", { name: "bug" })).toHaveAttribute(
    "href",
    "/p/MOD?q=label%3Abug",
  );
  expect(within(rowOf("needs design")).getByText("1 open · 3 done")).toBeInTheDocument();
  expect(within(rowOf("needs design")).getByRole("link", { name: "needs design" })).toHaveAttribute(
    "href",
    expect.stringContaining("label%3A%22needs+design%22"),
  );
});

test("showsAHintWhenThereAreNoLabels", async () => {
  labels.length = 0;
  renderApp("/p/MOD/labels");

  expect(await screen.findByText(/No labels yet/)).toBeInTheDocument();
});

test("clickingTheNameOpensTheFilteredList", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/labels");
  await screen.findByRole("list", { name: "Labels" });

  await user.click(within(rowOf("needs design")).getByRole("link", { name: "needs design" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ q: 'label:"needs design"' });
});

test("renameAutosavesTheName", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/labels");
  await screen.findByRole("list", { name: "Labels" });

  await user.click(within(rowOf("bug")).getByRole("button", { name: "Rename" }));
  const input = screen.getByLabelText("Name");
  await user.clear(input);
  await user.type(input, "defect");

  await waitFor(
    () =>
      expect(writes).toContainEqual({ method: "PATCH", id: "01LABEL0", body: { name: "defect" } }),
    { timeout: 3000 },
  );
});

test("descriptionAutosaves", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/labels");
  await screen.findByRole("list", { name: "Labels" });

  await user.type(within(rowOf("needs design")).getByLabelText("Description"), "Wait for mocks");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "01LABEL1",
        body: { description: "Wait for mocks" },
      }),
    { timeout: 3000 },
  );
});

test("paletteAndHexInputChangeTheColor", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/labels");
  await screen.findByRole("list", { name: "Labels" });
  const row = rowOf("needs design");

  await user.click(within(row).getByRole("button", { name: "Color" }));
  await user.click(within(row).getByRole("button", { name: "Color #0e8a16" }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "01LABEL1",
      body: { color: "#0e8a16" },
    }),
  );

  const hex = within(rowOf("needs design")).getByLabelText("Hex color");
  await user.clear(hex);
  await user.type(hex, "#123abc{Enter}");
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "01LABEL1", body: { color: "#123abc" } }),
  );

  await user.clear(hex);
  await user.type(hex, "{Enter}");
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "01LABEL1", body: { color: "" } }),
  );
});

test("aBadHexColorIsNotSent", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/labels");
  await screen.findByRole("list", { name: "Labels" });
  const row = rowOf("bug");

  await user.click(within(row).getByRole("button", { name: "Color" }));
  const hex = within(row).getByLabelText("Hex color");
  await user.clear(hex);
  await user.type(hex, "red{Enter}");

  expect(hex).toHaveAttribute("aria-invalid", "true");
  expect(writes).toEqual([]);
});

test("deleteAsksFirstAndSaysTheLabelIsRemovedFromItsTasks", async () => {
  const user = userEvent.setup();
  const first = tasks[0];
  if (!first) throw new Error("no fixture task");
  first.labels = [{ id: "01LABEL0", name: "bug", color: "#d73a4a" }];
  renderApp("/p/MOD/labels");
  await screen.findByRole("list", { name: "Labels" });

  await user.click(within(rowOf("bug")).getByRole("button", { name: "Delete" }));
  const dialog = await screen.findByRole("alertdialog");
  expect(dialog).toHaveTextContent("removed from its tasks");

  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  expect(writes).toEqual([]);

  await user.click(within(rowOf("bug")).getByRole("button", { name: "Delete" }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete label" }),
  );

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "DELETE", id: "01LABEL0", body: null }),
  );
  await waitFor(() => expect(screen.queryByRole("link", { name: "bug" })).not.toBeInTheDocument());
});
