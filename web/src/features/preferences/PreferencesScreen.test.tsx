import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { FakeNotification, stubNotifications } from "../../test/notifications";
import { renderApp } from "../../test/render";

afterEach(() => {
  vi.unstubAllGlobals();
});

// Each notification option has its own hint next to it.
function hintOf(toggle: HTMLElement) {
  const field = toggle.closest("div");
  if (field === null) throw new Error("toggle outside a field");
  return within(field);
}

test("editsPersistToPreferences", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  const actor = await screen.findByLabelText("Actor name");
  await user.clear(actor);
  await user.type(actor, "soichiro");
  expect(getPreferences().actor).toBe("soichiro");

  const template = screen.getByLabelText("Launch template");
  await user.clear(template);
  await user.type(template, "Work on {{id}: {{title}");
  expect(getPreferences().launchTemplate).toBe("Work on {id}: {title}");
  expect(screen.getByTestId("launch-preview")).toHaveTextContent("Work on MOD-42: Example task");

  await user.click(screen.getByRole("radio", { name: "Dark" }));
  expect(getPreferences().theme).toBe("dark");
});

test("forgetTokenClearsIt", async () => {
  const user = userEvent.setup();
  setPreferences({ token: "secret" });
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Forget token" }));

  expect(getPreferences().token).toBeNull();
  expect(screen.queryByRole("button", { name: "Forget token" })).toBeNull();
});

test("forgetTokenIsHiddenWithoutAToken", async () => {
  renderApp("/preferences");

  await screen.findByLabelText("Actor name");
  expect(screen.queryByRole("button", { name: "Forget token" })).toBeNull();
});

test("turningOnNotificationsAsksForPermission", async () => {
  const user = userEvent.setup();
  stubNotifications("default");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: "Notify when a refine finishes" });
  await user.click(toggle);

  expect(FakeNotification.permission).toBe("granted");
  expect(getPreferences().refineNotifications).toBe(true);
  expect(toggle).toBeChecked();

  await user.click(toggle);
  expect(getPreferences().refineNotifications).toBe(false);
});

test("refusedPermissionLeavesNotificationsOff", async () => {
  const user = userEvent.setup();
  stubNotifications("default");
  FakeNotification.answer = "denied";
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: "Notify when a refine finishes" });
  await user.click(toggle);

  expect(getPreferences().refineNotifications).toBe(false);
  expect(toggle).not.toBeChecked();
  expect(toggle).toBeDisabled();
  expect(hintOf(toggle).getByText(/blocked/i)).toBeInTheDocument();
});

test("notificationsUnavailableWithoutTheApi", async () => {
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: "Notify when a refine finishes" });
  expect(toggle).toBeDisabled();
  expect(hintOf(toggle).getByText(/not available/i)).toBeInTheDocument();
});

test("agentNotificationsHaveTheirOwnToggle", async () => {
  const user = userEvent.setup();
  stubNotifications("default");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: "Notify when an agent needs you" });
  await user.click(toggle);

  expect(FakeNotification.permission).toBe("granted");
  expect(getPreferences().agentNotifications).toBe(true);
  expect(getPreferences().refineNotifications).toBe(false);
  expect(toggle).toBeChecked();
  expect(screen.getByRole("checkbox", { name: "Notify when a refine finishes" })).not.toBeChecked();
  expect(hintOf(toggle).getByText(/an agent waits/i)).toBeInTheDocument();

  await user.click(toggle);
  expect(getPreferences().agentNotifications).toBe(false);
});
