import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { rememberProject } from "../../lib/lastVisited";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";

async function waitForRows() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
}

test("hideButtonNarrowsTheRailToIconsAndShowButtonBringsItBack", async () => {
  const user = userEvent.setup();
  const { container } = renderApp("/p/MOD");
  await waitForRows();
  expect(container.querySelector("[data-collapsed]")).toBeNull();

  await user.click(screen.getByRole("button", { name: "Hide sidebar" }));

  // The rail stays, so its links keep working.
  expect(screen.getByRole("navigation", { name: "Projects" })).toBeInTheDocument();
  expect(container.querySelector("[data-collapsed]")).not.toBeNull();
  expect(screen.queryByRole("button", { name: "Hide sidebar" })).toBeNull();
  expect(getPreferences().railCollapsed).toBe(true);

  await user.click(screen.getByRole("button", { name: "Show sidebar" }));

  expect(container.querySelector("[data-collapsed]")).toBeNull();
  expect(screen.getByRole("button", { name: "Hide sidebar" })).toBeInTheDocument();
  expect(getPreferences().railCollapsed).toBe(false);
});

test("modBTogglesRail", async () => {
  const user = userEvent.setup();
  const { container } = renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("{Control>}b{/Control}");
  expect(container.querySelector("[data-collapsed]")).not.toBeNull();

  await user.keyboard("{Control>}b{/Control}");
  expect(container.querySelector("[data-collapsed]")).toBeNull();
});

test("startsCollapsedWhenStoredSo", async () => {
  setPreferences({ railCollapsed: true });
  const { container } = renderApp("/p/MOD");
  await waitForRows();

  expect(screen.getByRole("button", { name: "Show sidebar" })).toBeInTheDocument();
  expect(screen.getByRole("navigation", { name: "Projects" })).toBeInTheDocument();
  expect(container.querySelector("[data-rail-collapsed]")).not.toBeNull();
});

test("collapsedRailStillNavigatesAndTheTooltipCarriesTheLabel", async () => {
  setPreferences({ railCollapsed: true });
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  const milestones = screen.getByRole("link", { name: "Milestones" });
  await user.hover(milestones);
  const tip = await screen.findByRole("tooltip");
  expect(tip).toHaveTextContent("Milestones");
  // A collapsed rail shows no labels, so the tooltip must not be hidden on wide screens.
  expect(tip.parentElement?.querySelector("[data-full-rail]")).toBeNull();

  await user.click(milestones);
  expect(await screen.findByRole("link", { name: "Milestones" })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

test("fullRailMarksItsTooltipsSoWideScreensHideThem", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.hover(screen.getByRole("link", { name: "Milestones" }));
  await screen.findByRole("tooltip");
  expect(document.querySelector("[data-full-rail]")).not.toBeNull();
});

test("iconRailBelowWideHasNoToggleAndIgnoresTheStoredChoice", async () => {
  setPreferences({ railCollapsed: true });
  mockViewport(900);
  const { container } = renderApp("/p/MOD");
  await screen.findByRole("navigation", { name: "Projects" });

  expect(screen.queryByRole("button", { name: "Show sidebar" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Hide sidebar" })).toBeNull();
  expect(container.querySelector("[data-collapsed]")).toBeNull();
});

test("showsTheVersionTheHealthEndpointReports", async () => {
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "c627798" })),
  );
  renderApp("/");

  expect(await screen.findByTestId("server-version")).toHaveTextContent("c627798");
});

test("keepsTheServerVersionOutOfTheMobileTopbarButShowsItInTheProjectMenu", async () => {
  mockViewport(767);
  server.use(
    http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "c627798" })),
  );
  renderApp("/");

  const trigger = await screen.findByRole("button", { name: "Project menu" });
  expect(screen.queryByTestId("server-version")).toBeNull();
  await userEvent.setup().click(trigger);
  const version = await screen.findByTestId("server-version");
  expect(version).toHaveTextContent("c627798");
  expect(screen.getByRole("banner", { hidden: true })).not.toContainElement(version);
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

test("showsTheUsageBadgeInThePhoneTopbarWithoutClicking", async () => {
  mockViewport(767);
  const resets = new Date(Date.now() + 3_600_000).toISOString();
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({
        five_hour: { utilization: 0.42, resets_at: resets, status: "allowed" },
        seven_day: null,
        received_at: new Date().toISOString(),
      }),
    ),
  );
  renderApp("/");

  // The rail may also be mounted (a drawer), so look only at the top bar.
  const banner = await screen.findByRole("banner");
  const badge = await within(banner).findByTestId("usage-badge");
  await waitFor(() => expect(badge).toHaveTextContent("42"));
  expect(within(banner).queryByTestId("usage-glance")).toBeNull();
});

test("windowTitleNamesTheSelectedProjectBeforeTheAppName", async () => {
  renderApp("/p/MOD");
  await waitForRows();
  await waitFor(() => expect(document.title).toMatch(/ · milepost$/));
  expect(document.title).not.toBe("milepost");
});

test("brandNameIsNotRepeatedInTheRail", async () => {
  const { container } = renderApp("/p/MOD");
  await waitForRows();
  expect(container.querySelector("aside")).not.toHaveTextContent(/^milepost/);
  expect(screen.queryByText("milepost", { selector: "aside span" })).toBeNull();
});

// Preferences sits outside /p/<prefix>, so the rail falls back to the project
// opened last and keeps its sections instead of reading "Projects".
test("keepsTheLastProjectInTheRailOnPreferences", async () => {
  rememberProject("MOD");
  renderApp("/preferences");

  const nav = await screen.findByRole("navigation", { name: "Projects" });
  expect(
    await within(nav).findByRole("button", { name: "Project: Minecraft mod" }),
  ).toBeInTheDocument();
  const sections = screen.getByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: "Tasks" })).toHaveAttribute("href", "/p/MOD");
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test("readsProjectsOnPreferencesWhenTheLastProjectIsGone", async () => {
  rememberProject("GONE");
  renderApp("/preferences");

  const nav = await screen.findByRole("navigation", { name: "Projects" });
  expect(await within(nav).findByRole("button", { name: "Projects" })).toBeInTheDocument();
  expect(screen.queryByRole("navigation", { name: "Project sections" })).toBeNull();
});
