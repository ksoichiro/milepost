import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { getPreferences, setPreferences } from "../../lib/preferences";
import * as push from "../../lib/push";
import { FakeNotification, stubNotifications } from "../../test/notifications";
import { renderApp } from "../../test/render";

// The real module needs a service worker; the screen only needs its answers.
function stubPush(state: push.PushState) {
  vi.spyOn(push, "getPushState").mockResolvedValue(state);
  return {
    enable: vi.spyOn(push, "enablePush").mockResolvedValue("on"),
    disable: vi.spyOn(push, "disablePush").mockResolvedValue(undefined),
    sync: vi.spyOn(push, "syncPush").mockResolvedValue(undefined),
  };
}

beforeEach(() => {
  stubPush("off");
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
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

const pushLabel = "Notify when an agent needs you";

test("pushSwitchReflectsTheSubscription", async () => {
  stubPush("on");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
});

test("turningPushOnSubscribesWithTheStoredQuietHours", async () => {
  const user = userEvent.setup();
  const calls = stubPush("off");
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeEnabled());
  await user.click(toggle);

  expect(calls.enable).toHaveBeenCalledWith({ start: "22:00", end: "07:00" });
  await waitFor(() => expect(toggle).toBeChecked());

  await user.click(toggle);
  expect(calls.disable).toHaveBeenCalledOnce();
  await waitFor(() => expect(toggle).not.toBeChecked());
});

test("quietHoursShowTheStoredValues", async () => {
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  expect(await screen.findByLabelText("Quiet hours from")).toHaveValue("22:00");
  expect(screen.getByLabelText("to")).toHaveValue("07:00");
});

test("changingAQuietTimeStoresItAndSyncsWhenPushIsOn", async () => {
  const calls = stubPush("on");
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  fireEvent.change(screen.getByLabelText("to"), { target: { value: "08:30" } });

  expect(getPreferences().pushQuietEnd).toBe("08:30");
  await waitFor(() => expect(calls.sync).toHaveBeenCalledWith({ start: "22:00", end: "08:30" }));
});

test("changingAQuietTimeWhilePushIsOffOnlyStoresIt", async () => {
  const calls = stubPush("off");
  renderApp("/preferences");

  const from = await screen.findByLabelText("Quiet hours from");
  // The app shell syncs once on load, which is not the edit under test.
  calls.sync.mockClear();
  fireEvent.change(from, { target: { value: "21:00" } });
  fireEvent.change(screen.getByLabelText("to"), { target: { value: "06:00" } });

  expect(getPreferences().pushQuietStart).toBe("21:00");
  expect(calls.sync).not.toHaveBeenCalled();
});

test("clearingOneQuietTimeRemovesTheWindow", async () => {
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  fireEvent.change(await screen.findByLabelText("to"), { target: { value: "" } });

  expect(getPreferences().pushQuietStart).toBe("");
  expect(getPreferences().pushQuietEnd).toBe("");
});

test("pushUnsupportedShowsAHintAndDisablesTheSwitch", async () => {
  stubPush("unsupported");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeDisabled());
  expect(hintOf(toggle).getByText(/needs https or localhost/i)).toBeInTheDocument();
});

test("pushBlockedShowsAHintAndDisablesTheSwitch", async () => {
  stubPush("blocked");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeDisabled());
  expect(hintOf(toggle).getByText(/blocked for this site/i)).toBeInTheDocument();
});

test("aHalfSetWindowIsStoredButNotSynced", async () => {
  const calls = stubPush("on");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  // The app shell syncs once on load, which is not the edit under test.
  calls.sync.mockClear();
  fireEvent.change(screen.getByLabelText("Quiet hours from"), { target: { value: "22:00" } });
  expect(getPreferences().pushQuietStart).toBe("22:00");
  expect(calls.sync).not.toHaveBeenCalled();

  fireEvent.change(screen.getByLabelText("Quiet hours to"), { target: { value: "07:00" } });
  await waitFor(() => expect(calls.sync).toHaveBeenCalledWith({ start: "22:00", end: "07:00" }));
});

test("syncsRunInOrder", async () => {
  const calls = stubPush("on");
  const order: string[] = [];
  let release: () => void = () => {};
  calls.sync.mockImplementation(async (quiet) => {
    // The app shell syncs once on load with the stored 06:00, which is not an edit.
    if (quiet.end === "06:00") return;
    order.push(`start ${quiet.end}`);
    if (quiet.end === "07:00") await new Promise<void>((resolve) => (release = resolve));
    order.push(`end ${quiet.end}`);
  });
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "06:00" });
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  fireEvent.change(screen.getByLabelText("Quiet hours to"), { target: { value: "07:00" } });
  fireEvent.change(screen.getByLabelText("Quiet hours to"), { target: { value: "08:00" } });
  await waitFor(() => expect(order).toEqual(["start 07:00"]));
  release();
  await waitFor(() =>
    expect(order).toEqual(["start 07:00", "end 07:00", "start 08:00", "end 08:00"]),
  );
});

test("aRejectedEnableShowsAnErrorAndLeavesTheSwitchOff", async () => {
  const user = userEvent.setup();
  const calls = stubPush("off");
  calls.enable.mockRejectedValue(new Error("The server did not accept the subscription."));
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeEnabled());
  await user.click(toggle);

  expect(await screen.findByRole("alert")).toHaveTextContent("did not accept");
  expect(toggle).not.toBeChecked();
  expect(toggle).toBeEnabled();
});

test("aRejectedDisableShowsAnErrorAndLeavesTheSwitchOn", async () => {
  const user = userEvent.setup();
  const calls = stubPush("on");
  calls.disable.mockRejectedValue(new Error("The server did not remove the subscription."));
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  await user.click(toggle);

  expect(await screen.findByRole("alert")).toHaveTextContent("did not remove");
  expect(toggle).toBeChecked();
});

test("aFailingPushStateCheckDoesNotLeaveTheSwitchDisabledForever", async () => {
  vi.spyOn(push, "getPushState").mockRejectedValue(new Error("boom"));
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() =>
    expect(hintOf(toggle).getByText(/needs https or localhost/i)).toBeInTheDocument(),
  );
});
