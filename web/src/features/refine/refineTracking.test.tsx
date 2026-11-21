import { act, screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, type MockInstance, test, vi } from "vitest";
import { queryKeys } from "../../api/queries";
import { trackStarted } from "../../api/refineRuns";
import type { components } from "../../api/schema";
import { toast, ToastHost } from "../../components/Toast";
import { tasks } from "../../test/handlers";
import { FakeNotification, stubNotifications } from "../../test/notifications";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { refinement } from "./fixtures";
import { useRefineCompletionAlerts } from "./refineTracking";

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
        default_backend: "claude",
        backends: [
          { name: "claude", available: true },
          { name: "codex", available: true },
        ],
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
        branches: [],
        agent_sessions: [],
        images: [],
      } satisfies Schemas["TaskDetail"]),
    ),
  );
}

let infoSpy: MockInstance<typeof toast.info>;

beforeEach(() => {
  infoSpy = vi.spyOn(toast, "info");
});

// Failure toasts are sticky and live in a module-level store, so one
// left behind would show up in the next test. Only those need closing: the
// others time out or were already closed by the test.
afterEach(() => {
  act(() => {
    infoSpy.mock.calls.forEach(([, options], index) => {
      const result = infoSpy.mock.results[index];
      if (options?.sticky && result?.type === "return") toast.dismiss(result.value);
    });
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

// Stopped from another tab: the owner did it, so this tab raises nothing.
test("noToastForAStoppedRun", async () => {
  const { queryClient } = await finishRun(
    "MOD-2",
    true,
    refinement({ state: "failed", error_kind: "cancelled" }),
  );

  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(0),
  );
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(infoSpy).not.toHaveBeenCalled();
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

test("completionToastExpiresWhenTaskIsOpen", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await finishRun("MOD-10", true, refinement({ state: "succeeded" }), "/p/MOD/tasks/MOD-10");
    expect(await screen.findByText("MOD-10 refined")).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(screen.queryByText("MOD-10 refined")).toBeNull();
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

test("openingTheTaskLaterDismissesCompletionToast", async () => {
  const { router } = await finishRun("MOD-13", true, refinement({ state: "succeeded" }));
  expect(await screen.findByText("MOD-13 refined")).toBeInTheDocument();

  await act(() =>
    router?.navigate({ to: "/p/$prefix/tasks/$id", params: { prefix: "MOD", id: "MOD-13" } }),
  );

  await waitFor(() => expect(screen.queryByText("MOD-13 refined")).toBeNull());
});

// The tab used to raise its own browser notification, which Android Chrome
// refuses. The server now sends a push for every finished run instead.
test("neverConstructsABrowserNotification", async () => {
  stubNotifications("granted");
  await finishRun("MOD-4", true, refinement({ state: "succeeded" }));

  expect(await screen.findByText("MOD-4 refined")).toBeInTheDocument();
  expect(FakeNotification.shown).toHaveLength(0);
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

test("finishedRunRefreshesTaskLists", async () => {
  // Not started here: no toast, but the list must still learn that the task now has a proposal waiting.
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

// A run that fails at once (claude missing, say) is gone before the first
// status poll can list it, so the tab never sees it disappear.
test("completionToastWhenRunEndedBeforeFirstStatus", async () => {
  serve(() => [], refinement({ state: "failed" }));
  trackStarted("MOD-6");
  const { queryClient } = renderWithProviders(<Harness />, { route: "/p/MOD" });

  expect(await screen.findByText("MOD-6 refine failed")).toBeInTheDocument();
  expect(queryClient).toBeDefined();
});

test("noSecondToastAfterAnEarlyFinishWasAnnounced", async () => {
  let current: Schemas["RunningRefinement"][] = [];
  serve(() => current, refinement({ state: "failed" }));
  trackStarted("MOD-7");
  const { queryClient } = renderWithProviders(<Harness />, { route: "/p/MOD" });
  expect(await screen.findByText("MOD-7 refine failed")).toBeInTheDocument();
  infoSpy.mockClear();

  // Another device runs the same task later. This tab did not start it.
  current = [runningEntry("MOD-7")];
  await queryClient.refetchQueries({ queryKey: queryKeys.refineStatus });
  current = [];
  await queryClient.refetchQueries({ queryKey: queryKeys.refineStatus });
  await new Promise((resolve) => setTimeout(resolve, 50));

  expect(infoSpy).not.toHaveBeenCalled();
});

// The status list and the task are read separately, so the list can lack a
// run that the task still shows as running. That is not a failure.
test("noFailureToastWhileNewestRunIsStillRunning", async () => {
  let newest = refinement({ state: "running", process_started_at: null, comment_id: null });
  let current = [runningEntry("MOD-8")];
  const base = tasks[0] as Schemas["Task"];
  const detail = () =>
    ({
      ...base,
      parent: { ...base, id: "", display_id: "" },
      children: [],
      related: [],
      comments: [],
      activity: [],
      refinements: [newest],
      pull_requests: [],
      branches: [],
      agent_sessions: [],
      images: [],
    }) satisfies Schemas["TaskDetail"];
  serve(() => current, newest);
  server.use(http.get("*/api/v1/tasks/:id", () => HttpResponse.json(detail())));
  trackStarted("MOD-8");
  const { queryClient } = renderWithProviders(<Harness />, { route: "/p/MOD" });
  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(1),
  );

  current = [];
  await queryClient.refetchQueries({ queryKey: queryKeys.refineStatus });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByText(/MOD-8/)).toBeNull();

  newest = refinement({ state: "succeeded" });
  await queryClient.refetchQueries({ queryKey: queryKeys.refineStatus });
  expect(await screen.findByText("MOD-8 refined")).toBeInTheDocument();
});
