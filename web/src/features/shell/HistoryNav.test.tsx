import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test } from "vitest";
import { setPreferences } from "../../lib/preferences";
import { renderApp } from "../../test/render";
import { mockViewport } from "../../test/viewport";

afterEach(() => {
  delete (window as unknown as { navigation?: unknown }).navigation;
});

async function waitForRows() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
}

test("backAndForwardMoveThroughTheHistoryFromTheRail", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  await user.click(screen.getByRole("link", { name: "Milestones" }));
  expect(screen.getByRole("link", { name: "Milestones" })).toHaveAttribute("aria-current", "page");

  await user.click(screen.getByRole("button", { name: "Go back" }));
  await waitForRows();
  expect(screen.getByRole("link", { name: "Tasks" })).toHaveAttribute("aria-current", "page");

  await user.click(screen.getByRole("button", { name: "Go forward" }));
  expect(await screen.findByRole("link", { name: "Milestones" })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

test("buttonsStayWhenTheRailIsHiddenNextToShowSidebar", async () => {
  setPreferences({ railCollapsed: true });
  renderApp("/p/MOD");
  await waitForRows();

  expect(screen.getByRole("button", { name: "Show sidebar" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Go back" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Go forward" })).toBeInTheDocument();
});

test("buttonsLeadTheTopBarOnAPhone", async () => {
  mockViewport(390);
  renderApp("/p/MOD");
  await waitForRows();

  const bar = screen.getByRole("banner");
  const buttons = within(bar).getAllByRole("button");
  expect(buttons[0]).toHaveAccessibleName("Go back");
  expect(buttons[1]).toHaveAccessibleName("Go forward");
});

test("buttonsAreDisabledWhereTheNavigationApiSaysThereIsNowhereToGo", async () => {
  const navigation = Object.assign(new EventTarget(), { canGoBack: false, canGoForward: true });
  (window as unknown as { navigation: unknown }).navigation = navigation;
  renderApp("/p/MOD");
  await waitForRows();

  expect(screen.getByRole("button", { name: "Go back" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Go forward" })).toBeEnabled();

  act(() => {
    navigation.canGoBack = true;
    navigation.canGoForward = false;
    navigation.dispatchEvent(new Event("currententrychange"));
  });

  expect(screen.getByRole("button", { name: "Go back" })).toBeEnabled();
  expect(screen.getByRole("button", { name: "Go forward" })).toBeDisabled();
});
