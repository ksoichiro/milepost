import { screen, waitFor } from "@testing-library/react";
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

  expect(await screen.findByText("project FUDA")).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/p/FUDA");
});

test("redirectsToFirstProjectWhenNoneRemembered", async () => {
  const { router } = renderApp("/");

  expect(await screen.findByText("project MOD")).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/p/MOD");
});

test("offersProjectCreationWhenThereAreNoProjects", async () => {
  server.use(http.get("*/api/v1/projects", () => HttpResponse.json([])));
  const { router } = renderApp("/");

  expect(await screen.findByRole("dialog", { name: "Create a project" })).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/");
});

test("appliesTaskListSearchDefaults", async () => {
  renderApp("/p/MOD?group=bogus");

  expect(await screen.findByText("group=priority q= done=false")).toBeInTheDocument();
});

test("remembersTheVisitedProject", async () => {
  renderApp("/p/FUDA/settings");

  expect(await screen.findByRole("heading", { name: "Settings" })).toBeInTheDocument();
  await waitFor(() => expect(localStorage.getItem("fuda.lastVisited.project")).toBe("FUDA"));
});
