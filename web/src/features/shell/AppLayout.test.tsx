import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { renderApp } from "../../test/render";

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
