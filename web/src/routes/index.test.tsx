import { screen, waitFor, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { rememberProject } from "../lib/lastVisited";
import { renderApp } from "../test/render";
import { server } from "../test/server";

test("rendersTheShell", async () => {
  renderApp("/p/MOD");

  expect(await screen.findByRole("navigation", { name: "Projects" })).toBeInTheDocument();
  expect(await screen.findByRole("heading", { name: "Tasks" })).toBeInTheDocument();
});

test("redirectsToLastVisitedProject", async () => {
  rememberProject("FUDA");
  const { router } = renderApp("/");

  expect(await screen.findByRole("listbox", { name: "Tasks" })).toHaveAttribute(
    "data-project",
    "FUDA",
  );
  expect(router.state.location.pathname).toBe("/p/FUDA");
});

test("redirectsToFirstProjectWhenNoneRemembered", async () => {
  const { router } = renderApp("/");

  expect(await screen.findByRole("listbox", { name: "Tasks" })).toHaveAttribute(
    "data-project",
    "MOD",
  );
  expect(router.state.location.pathname).toBe("/p/MOD");
});

test("offersProjectCreationWhenThereAreNoProjects", async () => {
  server.use(http.get("*/api/v1/projects", () => HttpResponse.json([])));
  const { router } = renderApp("/");

  const dialog = await screen.findByRole("dialog", { name: "Create a project" });
  expect(dialog).toBeInTheDocument();
  // The repository is made in Settings, so the dialog says where.
  expect(within(dialog).getByText(/use Create repository/)).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/");
});

test("appliesTaskListSearchDefaults", async () => {
  renderApp("/p/MOD?group=bogus");

  expect(await screen.findByRole("button", { name: "Priority" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(screen.getByRole("searchbox", { name: "Filter" })).toHaveValue("");
  expect(screen.getByRole("checkbox", { name: "Show finished" })).not.toBeChecked();
});

test("remembersTheVisitedProject", async () => {
  renderApp("/p/FUDA/settings");

  expect(await screen.findByRole("heading", { name: "Settings" })).toBeInTheDocument();
  await waitFor(() => expect(localStorage.getItem("milepost.lastVisited.project")).toBe("FUDA"));
});
