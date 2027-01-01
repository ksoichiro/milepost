import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import { useTask } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { offlineWait } from "../../test/runners";
import { server } from "../../test/server";
import { refinement } from "./fixtures";
import { RefineButton, RefineWaitNotice } from "./RefineButton";

type Schemas = components["schemas"];

afterEach(() => {
  vi.useRealTimers();
});

function Harness() {
  const query = useTask("MOD-1");
  return query.data ? <RefineButton task={query.data} /> : null;
}

function detailWith(refinements: Schemas["Refinement"][]): Schemas["TaskDetail"] {
  const base = tasks[0] as Schemas["Task"];
  return {
    ...base,
    parent: { ...base, id: "", display_id: "" },
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements,
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images: [],
  };
}

test("refineButtonStartsRun", async () => {
  const user = userEvent.setup();
  let current: Schemas["Refinement"][] = [];
  const started: string[] = [];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith(current))),
    http.post("*/api/v1/tasks/MOD-1/refinements", () => {
      const run = refinement({ state: "running", process_started_at: null, comment_id: null });
      started.push(run.id);
      current = [run];
      return HttpResponse.json(run, { status: 202 });
    }),
  );
  renderWithProviders(<Harness />);

  await user.click(await screen.findByRole("button", { name: "Refine" }));

  expect(await screen.findByRole("button", { name: "Waiting..." })).toBeDisabled();
  expect(started).toHaveLength(1);
});

function statusWith(backends: { name: string; available: boolean; reason?: string }[]) {
  return http.get("*/api/v1/refine/status", () =>
    HttpResponse.json({
      available: backends.some((entry) => entry.available),
      default_language: "Japanese",
      default_backend: "claude",
      backends,
      model: null,
      running: [],
    } satisfies Schemas["RefineStatus"]),
  );
}

test("refineButtonMenuStartsTheChosenBackend", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([]))),
    http.post("*/api/v1/tasks/MOD-1/refinements", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(refinement({ state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(<Harness />);

  await user.click(await screen.findByRole("button", { name: "Choose what refines" }));
  await user.click(await screen.findByRole("menuitem", { name: "Refine with Codex" }));

  await waitFor(() => expect(bodies).toEqual([{ backend: "codex" }]));
});

test("refineButtonClickUsesTheDefaultBackend", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([]))),
    http.post("*/api/v1/tasks/MOD-1/refinements", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(refinement({ state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(<Harness />);

  await user.click(await screen.findByRole("button", { name: "Refine" }));

  await waitFor(() => expect(bodies).toEqual([{ backend: "claude" }]));
});

test("refineButtonClickFallsBackToTheCliThatWasFound", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    statusWith([
      { name: "claude", available: false, reason: "claude not found" },
      { name: "codex", available: true },
    ]),
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([]))),
    http.post("*/api/v1/tasks/MOD-1/refinements", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(refinement({ state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(<Harness />);

  const button = await screen.findByRole("button", { name: "Refine" });
  await waitFor(() => expect(button).toHaveAttribute("title", "Refine with Codex"));
  await user.click(button);

  await waitFor(() => expect(bodies).toEqual([{ backend: "codex" }]));
});

test("refineButtonHasNoMenuWithOneBackend", async () => {
  server.use(
    statusWith([{ name: "claude", available: true }]),
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([]))),
  );
  renderWithProviders(<Harness />);

  await screen.findByRole("button", { name: "Refine" });
  expect(screen.queryByRole("button", { name: "Choose what refines" })).toBeNull();
});

test("refineButtonShowsElapsedTime", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const startedAt = new Date(Date.now() - 5000).toISOString();
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json(
        detailWith([
          refinement({
            state: "running",
            started_at: startedAt,
            process_started_at: startedAt,
            comment_id: null,
          }),
        ]),
      ),
    ),
  );
  renderWithProviders(<Harness />);

  expect(await screen.findByRole("button", { name: /^Refining\.\.\. 0:0[5-6]$/ })).toBeDisabled();
  await vi.advanceTimersByTimeAsync(5000);
  expect(await screen.findByRole("button", { name: /^Refining\.\.\. 0:1[0-1]$/ })).toBeDisabled();
});

// The indicator counts from started_at, which includes the wait for a free
// slot, so the button must too or the two clocks disagree.
test("refineButtonCountsFromStartNotFromProcessStart", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const startedAt = new Date(Date.now() - 20_000).toISOString();
  const processStartedAt = new Date(Date.now() - 5000).toISOString();
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json(
        detailWith([
          refinement({
            state: "running",
            started_at: startedAt,
            process_started_at: processStartedAt,
            comment_id: null,
          }),
        ]),
      ),
    ),
  );
  renderWithProviders(<Harness />);

  expect(
    await screen.findByRole("button", { name: /^Refining\.\.\. 0:(19|20|21)$/ }),
  ).toBeDisabled();
});

// While the run waits for a slot no timer runs, so the clock is stale when the
// process starts. The label must be current at once, not up to a second old.
test("refineButtonShowsCurrentTimeWhenProcessStarts", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const queued = refinement({
    state: "running",
    started_at: new Date().toISOString(),
    process_started_at: null,
    comment_id: null,
  });
  const { rerender } = renderWithProviders(<RefineButton task={detailWith([queued])} />);
  expect(screen.getByRole("button", { name: "Waiting..." })).toBeDisabled();

  await vi.advanceTimersByTimeAsync(30_000);
  const started = {
    ...queued,
    started_at: new Date(Date.now() - 3000).toISOString(),
    process_started_at: new Date().toISOString(),
  };
  rerender(<RefineButton task={detailWith([started])} />);
  await vi.advanceTimersByTimeAsync(0);

  expect(await screen.findByRole("button", { name: /^Refining\.\.\. 0:0[3-4]$/ })).toBeDisabled();
});

test("refineButtonDisabledWhenUnavailable", async () => {
  server.use(
    http.get("*/api/v1/refine/status", () =>
      HttpResponse.json({
        available: false,
        reason: "claude not found at /x.",
        default_language: "Japanese",
        default_backend: "claude",
        backends: [
          { name: "claude", available: true },
          { name: "codex", available: true },
        ],
        model: null,
        running: [],
      } satisfies Schemas["RefineStatus"]),
    ),
  );
  renderWithProviders(<Harness />);

  const button = await screen.findByRole("button", { name: "Refine" });
  await waitFor(() => expect(button).toBeDisabled());
  expect(button).toHaveAttribute("title", "claude not found at /x.");
});

test("refineButtonConflictShowsRunning", async () => {
  const user = userEvent.setup();
  const errorToast = vi.spyOn(toast, "error");
  let current: Schemas["Refinement"][] = [];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith(current))),
    http.post("*/api/v1/tasks/MOD-1/refinements", () => {
      // Another client started the run first.
      current = [refinement({ state: "running", process_started_at: null, comment_id: null })];
      return HttpResponse.json(
        { title: "Conflict", status: 409, detail: "a refinement is already running" },
        { status: 409 },
      );
    }),
  );
  renderWithProviders(<Harness />);

  await user.click(await screen.findByRole("button", { name: "Refine" }));

  expect(await screen.findByRole("button", { name: "Waiting..." })).toBeDisabled();
  expect(errorToast).not.toHaveBeenCalled();
});

test("taskPollsWhileRefining", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let reads = 0;
  let current = [refinement({ state: "running", process_started_at: null, comment_id: null })];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => {
      reads += 1;
      return HttpResponse.json(detailWith(current));
    }),
  );
  renderWithProviders(<Harness />);
  await screen.findByRole("button", { name: "Waiting..." });
  const afterFirst = reads;

  await vi.advanceTimersByTimeAsync(3100);
  await waitFor(() => expect(reads).toBeGreaterThan(afterFirst));

  current = [refinement()];
  await vi.advanceTimersByTimeAsync(3100);
  await screen.findByRole("button", { name: "Refine" });
  const afterFinish = reads;
  await vi.advanceTimersByTimeAsync(10_000);
  expect(reads).toBe(afterFinish);
});

test("stopButtonStopsTheRunningRefinement", async () => {
  const user = userEvent.setup();
  let current = [refinement({ id: "01RUN", state: "running", process_started_at: null })];
  const stopped: string[] = [];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith(current))),
    http.post("*/api/v1/tasks/MOD-1/refinements/:rid/stop", ({ params }) => {
      stopped.push(String(params.rid));
      const ended = refinement({ id: "01RUN", state: "failed", error_kind: "cancelled" });
      current = [ended];
      return HttpResponse.json(ended);
    }),
  );
  renderWithProviders(<Harness />);

  expect(await screen.findByRole("button", { name: "Waiting..." })).toBeDisabled();
  // No confirmation: stopping is cheap and Retry undoes it.
  await user.click(screen.getByRole("button", { name: "Stop" }));

  await waitFor(() => expect(stopped).toEqual(["01RUN"]));
  expect(await screen.findByRole("button", { name: "Refine" })).toBeEnabled();
  expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
});

test("noStopButtonWhileIdle", async () => {
  server.use(http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([]))));
  renderWithProviders(<Harness />);

  expect(await screen.findByRole("button", { name: "Refine" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
});

test("aRefineThatWaitsForARunnerSaysWhyAndCanBeCanceled", async () => {
  const user = userEvent.setup();
  const run = refinement({ state: "running", process_started_at: null, comment_id: null });
  let stopped = 0;
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([run]))),
    http.get("*/api/v1/refine/status", () =>
      HttpResponse.json({
        available: true,
        backends: [{ name: "claude", available: true }],
        default_backend: "claude",
        default_language: "",
        model: null,
        running: [
          {
            refinement_id: run.id,
            display_id: "MOD-1",
            project_prefix: "MOD",
            title: "t",
            queued: false,
            started_at: "2026-12-01T05:00:00Z",
            runner_wait: offlineWait,
          },
        ],
      }),
    ),
    http.post("*/api/v1/tasks/MOD-1/refinements/:id/stop", () => {
      stopped++;
      return HttpResponse.json({ ...run, state: "stopped" });
    }),
  );
  function Notice() {
    const task = useTask("MOD-1").data;
    return task ? (
      <>
        <RefineButton task={task} />
        <RefineWaitNotice task={task} />
      </>
    ) : null;
  }
  renderWithProviders(<Notice />);
  expect(
    await screen.findByText(/Waiting for a runner\. studio is offline since/),
  ).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Waiting..." })).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(stopped).toBe(1));
});

test("refineButtonFollowsTheProjectNotTheServer", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  const answer = (claude: boolean, codex: boolean): Schemas["RefineStatus"] => ({
    available: claude || codex,
    reason: "claude not found.",
    default_language: "Japanese",
    default_backend: "claude",
    backends: [
      { name: "claude", available: claude },
      { name: "codex", available: codex },
    ],
    model: null,
    running: [],
  });
  server.use(
    http.get("*/api/v1/refine/status", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("project") === "MOD"
          ? answer(false, true)
          : answer(false, false),
      ),
    ),
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(detailWith([]))),
    http.post("*/api/v1/tasks/MOD-1/refinements", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(refinement({ state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(<Harness />);

  await user.click(await screen.findByTitle("Refine with Codex"));
  await waitFor(() => expect(bodies).toEqual([{ backend: "codex" }]));
});
