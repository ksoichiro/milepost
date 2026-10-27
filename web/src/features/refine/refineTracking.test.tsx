import { act, screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import { queryKeys } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast, ToastHost } from "../../components/Toast";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { refinement } from "./fixtures";
import { trackStarted, useRefineCompletionToasts } from "./refineTracking";

type Schemas = components["schemas"];

function Harness() {
  useRefineCompletionToasts();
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
      } satisfies Schemas["TaskDetail"]),
    ),
  );
}

afterEach(() => {
  toast.dismiss(0);
});

async function finishRun(displayID: string, tracked: boolean, newest: Schemas["Refinement"]) {
  let current = [runningEntry(displayID)];
  serve(() => current, newest);
  if (tracked) trackStarted(displayID);
  const { queryClient } = renderWithProviders(<Harness />, { route: "/p/MOD" });
  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(1),
  );
  current = [];
  await queryClient.invalidateQueries({ queryKey: queryKeys.refineStatus });
  return queryClient;
}

test("completionToastForTrackedOnly", async () => {
  await finishRun("MOD-1", true, refinement({ state: "succeeded" }));

  expect(await screen.findByText("MOD-1 refined")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Open" })).toBeInTheDocument();
});

test("completionToastReportsFailure", async () => {
  await finishRun("MOD-2", true, refinement({ state: "failed" }));

  expect(await screen.findByText("MOD-2 refine failed")).toBeInTheDocument();
});

test("completionToastStaysUntilDismissed", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    await finishRun("MOD-4", true, refinement({ state: "succeeded" }));
    expect(await screen.findByText("MOD-4 refined")).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(60000);
    });
    expect(screen.getByText("MOD-4 refined")).toBeInTheDocument();
  } finally {
    vi.useRealTimers();
  }
});

test("noToastForUntrackedRun", async () => {
  const queryClient = await finishRun("MOD-3", false, refinement({ state: "succeeded" }));

  await waitFor(() =>
    expect(
      queryClient.getQueryData<Schemas["RefineStatus"]>(queryKeys.refineStatus)?.running,
    ).toHaveLength(0),
  );
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByText(/MOD-3/)).toBeNull();
});
