import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
import { savedFilters, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";

const bugs = {
  id: "01FILTER0",
  name: "Bugs",
  query: "label:bug",
  text: "",
  judge: false,
  created_at: "2026-11-28T00:00:00Z",
  updated_at: "2026-11-28T00:00:00Z",
};

beforeEach(() => {
  savedFilters.length = 0;
});

test("clickingAChipAppliesItsQuery", async () => {
  savedFilters.push(bugs);
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");

  await user.click(await screen.findByRole("button", { name: "Bugs" }));

  await waitFor(() => expect(router.state.location.search).toMatchObject({ q: "label:bug" }));
  expect(screen.getByRole("button", { name: "Bugs" })).toHaveAttribute("aria-pressed", "true");
});

test("savesTheCurrentQueryUnderAName", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD?q=priority%3AP0");

  await user.click(await screen.findByRole("button", { name: "Save filter" }));
  await user.type(screen.getByLabelText("Filter name"), "Urgent");
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "saved-filters",
      body: { name: "Urgent", query: "priority:P0" },
    }),
  );
  expect(await screen.findByRole("button", { name: "Urgent" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Save filter" })).not.toBeInTheDocument();
});

test("noSaveButtonWithoutAQueryOrForAnAlreadySavedOne", async () => {
  savedFilters.push(bugs);
  renderApp("/p/MOD?q=label%3Abug");

  await screen.findByRole("button", { name: "Bugs" });
  expect(screen.queryByRole("button", { name: "Save filter" })).not.toBeInTheDocument();
});

test("renamesAndDeletesInEditMode", async () => {
  savedFilters.push(bugs);
  const user = userEvent.setup();
  renderApp("/p/MOD");

  await user.click(await screen.findByRole("button", { name: "Edit" }));
  const input = screen.getByLabelText("Name of Bugs");
  await user.clear(input);
  await user.type(input, "Defects");
  await user.click(screen.getByRole("button", { name: "Rename" }));
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "01FILTER0", body: { name: "Defects" } }),
  );

  await user.click(await screen.findByRole("button", { name: "Delete Defects" }));
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "DELETE", id: "01FILTER0", body: null }),
  );
  await waitFor(() => expect(savedFilters).toHaveLength(0));
});
