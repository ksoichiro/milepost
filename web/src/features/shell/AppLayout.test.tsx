import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";

async function waitForRows() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
}

test("hideButtonHidesRailAndShowButtonBringsItBack", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.click(screen.getByRole("button", { name: "Hide sidebar" }));

  expect(screen.queryByRole("navigation", { name: "Projects" })).toBeNull();
  expect(getPreferences().railCollapsed).toBe(true);

  await user.click(screen.getByRole("button", { name: "Show sidebar" }));

  expect(await screen.findByRole("navigation", { name: "Projects" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Show sidebar" })).toBeNull();
  expect(getPreferences().railCollapsed).toBe(false);
});

test("modBTogglesRail", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("{Control>}b{/Control}");
  expect(screen.queryByRole("navigation", { name: "Projects" })).toBeNull();

  await user.keyboard("{Control>}b{/Control}");
  expect(await screen.findByRole("navigation", { name: "Projects" })).toBeInTheDocument();
});

test("startsHiddenWhenStoredSo", async () => {
  setPreferences({ railCollapsed: true });
  renderApp("/p/MOD");
  await waitForRows();

  expect(screen.getByRole("button", { name: "Show sidebar" })).toBeInTheDocument();
  expect(screen.queryByRole("navigation", { name: "Projects" })).toBeNull();
});

test("showsTheVersionTheHealthEndpointReports", async () => {
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "c627798" })),
  );
  renderApp("/");

  expect(await screen.findByTestId("server-version")).toHaveTextContent("c627798");
});

test("showsTheServerVersionInTheMobileTopbar", async () => {
  mockViewport(767);
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "c627798" })),
  );
  renderApp("/");

  const version = await screen.findByTestId("server-version");
  expect(screen.getByRole("banner")).toContainElement(version);
});

test("omitsTheVersionWhenHealthFails", async () => {
  server.use(http.get("*/api/v1/health", () => HttpResponse.error()));
  renderApp("/");

  await waitForRows();
  expect(screen.queryByTestId("server-version")).toBeNull();
});

test("barPositionPreferenceMovesThePhoneBarOnlyOnPhones", async () => {
  setPreferences({ topbarBottom: true });
  mockViewport(767);
  const { container, unmount } = renderApp("/");
  await screen.findByRole("banner");
  expect(container.querySelector("[data-topbar-bottom]")).not.toBeNull();
  unmount();

  mockViewport(1280);
  const wide = renderApp("/");
  await screen.findByRole("navigation", { name: "Projects" });
  expect(wide.container.querySelector("[data-topbar-bottom]")).toBeNull();
});
