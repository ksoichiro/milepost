import { act, screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, type MockInstance, test, vi } from "vitest";
import { queryKeys } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast, ToastHost } from "../../components/Toast";
import { setPreferences } from "../../lib/preferences";
import { tasks } from "../../test/handlers";
import { FakeNotification, stubNotifications } from "../../test/notifications";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { refinement } from "./fixtures";
import { trackStarted, useRefineCompletionAlerts } from "./refineTracking";

type Schemas = components["schemas"];

function Harness() {
  useRefineCompletionAlerts();
  return <ToastHost />;
}

function runningEntry(displayID: string): Schemas["RunningRefinement"] {
  return {
    refinement_id: "01REF1",
    display_id: displayID,
    title: "Something",
    project_prefix: "MOD",
    queued: false,
    started_at: new Date().toISOString(),
  };
}

function serve(list: () => Schemas["RunningRefinement"][], newest: Schemas["Refinement"]) {
  const base = tasks[0] as Schemas["Task"];
  server.use(
    http.get("*/api/v1/refine/status", () =>
      HttpResponse.json({
        available: true,
        default_language: "Japanese",
        model: null,
        running: list(),
      } satisfies Schemas["RefineStatus"]),
    ),
    http.get("*/api/v1/tasks/:id", () =>
      HttpResponse.json({
        ...base,
        parent: { ...base, id: "", display_id: "" },
        children: [],
        related: [],
        comments: [],
        activity: [],
        refinements: [newest],
        pull_requests: [],
        agent_sessions: [],
      } satisfies Schemas["TaskDetail"]),
    ),
  );
}

let infoSpy: MockInstance<typeof toast.info>;

beforeEach(() => {
  infoSpy = vi.spyOn(toast, "info");
});

// Failure toasts are sticky and live in a module-level store, so one
// left behind would show up in the next test.
afterEach(() => {
  act(() => {
    for (const result of infoSpy.mock.results) {
      if (result.type === "return") toast.dismiss(result.value);
    }
  });
  infoSpy.mockRestore();
  vi.unstubAllGlobals();
});

async function finishRun(
  displayID: string,
  tracked: boolean,
  newest: Schemas["Refinement"],
  route = "/p/MOD",
) {
  let current = [runningEntry(displayID)];
  serve(() => current, newest);
  if (tracked) trackStarted(displayID);
  const rendered = renderWithProviders(<Harness />, { route });
  const { queryClient } = rendered;
  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(1),
  );
  current = [];
  await queryClient.invalidateQueries({ queryKey: queryKeys.refineStatus });
  // Rendered with a route, so the router is always there.
  return { queryClient, router: "router" in rendered ? rendered.router : undefined };
}

test("completionToastForTrackedOnly", async () => {
  await finishRun("MOD-1", true, refinement({ state: "succeeded" }));

  expect(await screen.findByText("MOD-1 refined")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Open" })).toBeInTheDocument();
});

test("completionToastSaysWhenApplied", async () => {
  await finishRun("MOD-1", true, refinement({ state: "succeeded", auto_applied: true }));

  expect(await screen.findByText("MOD-1 refined and applied")).toBeInTheDocument();
});

test("completionToastReportsFailure", async () => {
  await finishRun("MOD-2", true, refinement({ state: "failed" }));

  expect(await screen.findByText("MOD-2 refine failed")).toBeInTheDocument();
});

test("successToastExpiresOnItsOwn", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await finishRun("MOD-4", true, refinement({ state: "succeeded" }));
    expect(await screen.findByText("MOD-4 refined")).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(screen.queryByText("MOD-4 refined")).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

test("failureToastStaysUntilDismissed", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await finishRun("MOD-14", true, refinement({ state: "failed" }));
    expect(await screen.findByText("MOD-14 refine failed")).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(60000);
    });
    expect(screen.getByText("MOD-14 refine failed")).toBeInTheDocument();
  } finally {
    vi.useRealTimers();
  }
});

test("completionToastAndNotificationExpireWhenTaskIsOpen", async () => {
  stubNotifications("granted");
  setPreferences({ refineNotifications: true });
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await finishRun("MOD-10", true, refinement({ state: "succeeded" }), "/p/MOD/tasks/MOD-10");
    expect(await screen.findByText("MOD-10 refined")).toBeInTheDocument();
    await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));

    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(screen.queryByText("MOD-10 refined")).toBeNull();
    expect(FakeNotification.shown[0]?.closed).toBe(true);
  } finally {
    vi.useRealTimers();
  }
});

test("failureToastStaysWhenAnotherTaskIsOpen", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await finishRun("MOD-11", true, refinement({ state: "failed" }), "/p/MOD/tasks/MOD-12");
    expect(await screen.findByText("MOD-11 refine failed")).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(60000);
    });
    expect(screen.getByText("MOD-11 refine failed")).toBeInTheDocument();
  } finally {
    vi.useRealTimers();
  }
});

test("openingTheTaskLaterDismissesCompletionAlerts", async () => {
  stubNotifications("granted");
  setPreferences({ refineNotifications: true });
  const { router } = await finishRun("MOD-13", true, refinement({ state: "succeeded" }));
  expect(await screen.findByText("MOD-13 refined")).toBeInTheDocument();
  await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));

  await act(() =>
    router?.navigate({ to: "/p/$prefix/tasks/$id", params: { prefix: "MOD", id: "MOD-13" } }),
  );

  await waitFor(() => expect(screen.queryByText("MOD-13 refined")).toBeNull());
  expect(FakeNotification.shown[0]?.closed).toBe(true);
});

test("noToastForUntrackedRun", async () => {
  const { queryClient } = await finishRun("MOD-3", false, refinement({ state: "succeeded" }));

  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(0),
  );
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByText(/MOD-3/)).toBeNull();
});

test("notifiesAnyRunWhenEnabled", async () => {
  stubNotifications("granted");
  setPreferences({ refineNotifications: true });
  await finishRun("MOD-4", false, refinement({ state: "succeeded" }));

  await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));
  const shown = FakeNotification.shown[0];
  expect(shown?.title).toBe("MOD-4 refined");
  expect(shown?.options).toMatchObject({ body: "Something", tag: "01REF1" });
  // Notifications go to every finished run, the toast only to this tab's own.
  expect(screen.queryByText("MOD-4 refined")).toBeNull();
});

test("notificationReportsFailureAlongsideToast", async () => {
  stubNotifications("granted");
  setPreferences({ refineNotifications: true });
  await finishRun("MOD-5", true, refinement({ state: "failed" }));

  expect(await screen.findByText("MOD-5 refine failed")).toBeInTheDocument();
  await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));
  expect(FakeNotification.shown[0]?.title).toBe("MOD-5 refine failed");
});

test("notificationClickOpensTask", async () => {
  stubNotifications("granted");
  setPreferences({ refineNotifications: true });
  const { router } = await finishRun("MOD-6", false, refinement({ state: "succeeded" }));

  await waitFor(() => expect(FakeNotification.shown).toHaveLength(1));
  const shown = FakeNotification.shown[0];
  shown?.onclick?.();

  await waitFor(() => expect(router?.state.location.pathname).toBe("/p/MOD/tasks/MOD-6"));
  expect(shown?.closed).toBe(true);
});

test("noNotificationWhenDisabled", async () => {
  stubNotifications("granted");
  await finishRun("MOD-7", true, refinement({ state: "succeeded" }));

  expect(await screen.findByText("MOD-7 refined")).toBeInTheDocument();
  expect(FakeNotification.shown).toHaveLength(0);
});

test("noNotificationWithoutPermission", async () => {
  stubNotifications("denied");
  setPreferences({ refineNotifications: true });
  await finishRun("MOD-8", true, refinement({ state: "succeeded" }));

  expect(await screen.findByText("MOD-8 refined")).toBeInTheDocument();
  expect(FakeNotification.shown).toHaveLength(0);
});

test("finishedRunRefreshesTaskLists", async () => {
  // Not started here and notifications off: no toast, but the list must still
  // learn that the task now has a proposal waiting.
  let current = [runningEntry("MOD-5")];
  serve(() => current, refinement({ state: "succeeded" }));
  const { queryClient } = renderWithProviders(<Harness />, { route: "/p/MOD" });
  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(1),
  );
  const invalidate = vi.spyOn(queryClient, "invalidateQueries");
  current = [];
  await queryClient.refetchQueries({ queryKey: queryKeys.refineStatus });

  await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ["tasks"] }));
});
