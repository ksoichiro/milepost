import { act, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import { queryKeys } from "../../api/queries";
import type { components } from "../../api/schema";
import { setPreferences } from "../../lib/preferences";
import { FakeNotification, stubNotifications } from "../../test/notifications";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { useAgentAlerts } from "./agentAlerts";

type Attention = components["schemas"]["AgentAttention"];

function Harness() {
  useAgentAlerts();
  return null;
}

function item(displayID: string, badge: string, extra: Partial<Attention> = {}): Attention {
  return {
    session_id: `S-${displayID}`,
    display_id: displayID,
    project_prefix: "MOD",
    title: `Title of ${displayID}`,
    badge,
    question: false,
    ...extra,
  };
}

let requests = 0;

function serve(list: () => Attention[]) {
  requests = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/attention", () => {
      requests++;
      return HttpResponse.json({ items: list() });
    }),
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

// Renders with the given first response, waits for it, then switches the
// server to the second one and refetches.
async function change(first: Attention[], second: Attention[], route = "/p/MOD") {
  let current = first;
  serve(() => current);
  const rendered = renderWithProviders(<Harness />, { route });
  const { queryClient } = rendered;
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.agentAttention)).toBeDefined());
  current = second;
  await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.agentAttention }));
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.agentAttention)).toEqual(second));
  return { queryClient, router: "router" in rendered ? rendered.router : undefined };
}

function enable() {
  stubNotifications("granted");
  setPreferences({ agentNotifications: true });
}

test("notifiesEachWaitingBadge", async () => {
  enable();
  await change(
    [
      item("MOD-1", "working"),
      item("MOD-2", "working"),
      item("MOD-3", "working"),
      item("MOD-4", "working"),
    ],
    [
      item("MOD-1", "your_turn"),
      item("MOD-2", "needs_you"),
      item("MOD-3", "needs_you", { question: true }),
      item("MOD-4", "failed"),
    ],
  );

  await waitFor(() => expect(FakeNotification.shown).toHaveLength(4));
  expect(FakeNotification.shown.map((shown) => shown.title)).toEqual([
    "Your turn: MOD-1",
    "Approval needed: MOD-2",
    "Question: MOD-3",
    "Failed: MOD-4",
  ]);
  expect(FakeNotification.shown[0]?.options).toMatchObject({
    body: "Title of MOD-1",
    tag: "agent-S-MOD-1-your_turn",
  });
});

test("firstResponseIsOnlyTheBaseline", async () => {
  enable();
  await change(
    [item("MOD-1", "your_turn")],
    [item("MOD-1", "your_turn"), item("MOD-2", "working")],
  );

  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(FakeNotification.shown).toHaveLength(0);
});

test("sameBadgeOfSameSessionDoesNotNotifyAgain", async () => {
  enable();
  // idle and stopped share the Your turn badge, so the server reports no change.
  await change([item("MOD-1", "your_turn")], [item("MOD-1", "your_turn")]);

  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(FakeNotification.shown).toHaveLength(0);
});

test("newSessionOrNewTaskNotifies", async () => {
  enable();
  await change(
    [item("MOD-1", "failed")],
    [item("MOD-1", "failed", { session_id: "S-NEW" }), item("MOD-2", "failed")],
  );

  await waitFor(() => expect(FakeNotification.shown).toHaveLength(2));
});

test("noPollingWhileOff", async () => {
  stubNotifications("granted");
  serve(() => [item("MOD-1", "working")]);
  renderWithProviders(<Harness />, { route: "/p/MOD" });

  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(requests).toBe(0);
});

test("noPollingWithoutPermission", async () => {
  stubNotifications("denied");
  setPreferences({ agentNotifications: true });
  serve(() => [item("MOD-1", "working")]);
  renderWithProviders(<Harness />, { route: "/p/MOD" });

  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(requests).toBe(0);
});

test("clickOpensAgentTab", async () => {
  enable();
  const { router } = await change([item("MOD-6", "working")], [item("MOD-6", "your_turn")]);

  await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));
  const shown = FakeNotification.shown[0];
  act(() => shown?.onclick?.());

  await waitFor(() => expect(router?.state.location.pathname).toBe("/p/MOD/tasks/MOD-6"));
  expect(router?.state.location.search).toMatchObject({ tab: "agent" });
  expect(shown?.closed).toBe(true);
});

test("closesAfterAWhileWhenTaskIsOpen", async () => {
  enable();
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await change([item("MOD-7", "working")], [item("MOD-7", "your_turn")], "/p/MOD/tasks/MOD-7");
    await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));
    expect(FakeNotification.shown[0]?.closed).toBe(false);

    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(FakeNotification.shown[0]?.closed).toBe(true);
  } finally {
    vi.useRealTimers();
  }
});

test("staysWhenAnotherTaskIsOpenUntilTheTaskIsOpened", async () => {
  enable();
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const { router } = await change(
      [item("MOD-8", "working")],
      [item("MOD-8", "needs_you")],
      "/p/MOD/tasks/MOD-9",
    );
    await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));
    act(() => {
      vi.advanceTimersByTime(60000);
    });
    expect(FakeNotification.shown[0]?.closed).toBe(false);

    await act(() =>
      router?.navigate({ to: "/p/$prefix/tasks/$id", params: { prefix: "MOD", id: "MOD-8" } }),
    );
    await waitFor(() => expect(FakeNotification.shown[0]?.closed).toBe(true));
  } finally {
    vi.useRealTimers();
  }
});
