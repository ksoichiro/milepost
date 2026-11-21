import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { queryKeys, useRefineStatus } from "../../api/queries";
import type { components } from "../../api/schema";
import { server } from "../../test/server";
import { renderWithProviders } from "../../test/render";
import { RefineIndicator } from "./RefineIndicator";

type Schemas = components["schemas"];

function running(
  id: number,
  overrides: Partial<Schemas["RunningRefinement"]> = {},
): Schemas["RunningRefinement"] {
  return {
    refinement_id: `01REF${id}`,
    display_id: `MOD-${id}`,
    title: `Task number ${id}`,
    project_prefix: "MOD",
    queued: false,
    started_at: new Date(Date.now() - 65_000).toISOString(),
    ...overrides,
  };
}

function serveStatus(list: Schemas["RunningRefinement"][]) {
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
        running: list,
      } satisfies Schemas["RefineStatus"]),
    ),
  );
}

test("indicatorHiddenWhenIdle", async () => {
  serveStatus([]);
  const { container, queryClient } = renderWithProviders(<RefineIndicator variant="rail" />, {
    route: "/p/MOD",
  });

  await waitFor(() => expect(queryClient.getQueryData(queryKeys.refineStatus)).toBeDefined());
  expect(container.querySelector("button")).toBeNull();
});

test("indicatorShowsCountBadge", async () => {
  serveStatus([running(1), running(2), running(3, { queued: true })]);
  renderWithProviders(<RefineIndicator variant="rail" />, { route: "/p/MOD" });

  const button = await screen.findByRole("button", { name: "2 refining, 1 waiting" });
  expect(button).toHaveAttribute("title", "2 refining, 1 waiting");
  expect(button).toHaveTextContent(/^3$/);
});

test("indicatorOmitsWaitingWhenNoneQueued", async () => {
  serveStatus([running(1)]);
  renderWithProviders(<RefineIndicator variant="topbar" />, { route: "/p/MOD" });

  expect(await screen.findByRole("button", { name: "1 refining" })).toBeInTheDocument();
});

test("indicatorPopoverLists", async () => {
  const user = userEvent.setup();
  serveStatus([running(1), running(2, { queued: true, title: "Waiting task" })]);
  const rendered = renderWithProviders(<RefineIndicator variant="rail" />, {
    route: "/p/FUDA",
  });

  await user.click(await screen.findByRole("button", { name: "1 refining, 1 waiting" }));

  const list = screen.getByRole("list", { name: "Refinements in progress" });
  const rows = within(list).getAllByRole("link");
  expect(rows).toHaveLength(2);
  expect(within(rows[0] as HTMLElement).getByLabelText("Running")).toBeInTheDocument();
  expect(rows[0]).toHaveTextContent("MOD-1");
  expect(rows[0]).toHaveTextContent("Task number 1");
  expect(rows[0]).toHaveTextContent(/1:0[5-9]$/);
  expect(within(rows[1] as HTMLElement).getByLabelText("Waiting")).toBeInTheDocument();

  await user.click(rows[1] as HTMLElement);
  if (!("router" in rendered)) throw new Error("expected a router");
  expect(rendered.router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2");
});

// The sticky rail is its own stacking context, so a panel rendered inside it
// would sit below the positioned rows of the task list.
test("indicatorPanelRendersOutsideTheRail", async () => {
  const user = userEvent.setup();
  serveStatus([running(1)]);
  const { container } = renderWithProviders(<RefineIndicator variant="rail" />, {
    route: "/p/MOD",
  });

  await user.click(await screen.findByRole("button", { name: "1 refining" }));

  const list = screen.getByRole("list", { name: "Refinements in progress" });
  expect(list.parentElement).toBe(document.body);
  expect(container.contains(list)).toBe(false);
  await user.click(list);
  expect(screen.getByRole("list", { name: "Refinements in progress" })).toBeInTheDocument();
});

test("indicatorPopoverClosesOnEscape", async () => {
  const user = userEvent.setup();
  serveStatus([running(1)]);
  renderWithProviders(<RefineIndicator variant="rail" />, { route: "/p/MOD" });

  await user.click(await screen.findByRole("button", { name: "1 refining" }));
  expect(screen.getByRole("list", { name: "Refinements in progress" })).toBeInTheDocument();
  // The shortcut layer skips a handled key, so Escape does not also close
  // the task detail behind the popover.
  let prevented = false;
  const spy = (event: KeyboardEvent) => {
    prevented = event.defaultPrevented;
  };
  window.addEventListener("keydown", spy);
  await user.keyboard("{Escape}");
  window.removeEventListener("keydown", spy);
  expect(prevented).toBe(true);

  expect(screen.queryByRole("list", { name: "Refinements in progress" })).toBeNull();
});

test("indicatorPopoverStaysClosedWhenRunsReturn", async () => {
  const user = userEvent.setup();
  serveStatus([running(1)]);
  const { queryClient } = renderWithProviders(<RefineIndicator variant="rail" />, {
    route: "/p/MOD",
  });
  await user.click(await screen.findByRole("button", { name: "1 refining" }));
  expect(screen.getByRole("list", { name: "Refinements in progress" })).toBeInTheDocument();

  const status = (list: Schemas["RunningRefinement"][]): Schemas["RefineStatus"] => ({
    available: true,
    default_language: "Japanese",
    default_backend: "claude",
    backends: [
      { name: "claude", available: true },
      { name: "codex", available: true },
    ],
    model: null,
    running: list,
  });
  act(() => queryClient.setQueryData(queryKeys.refineStatus, status([])));
  await waitFor(() => expect(screen.queryByRole("button", { name: /refining/ })).toBeNull());
  act(() => queryClient.setQueryData(queryKeys.refineStatus, status([running(2)])));

  const button = await screen.findByRole("button", { name: "1 refining" });
  expect(button).toHaveAttribute("aria-expanded", "false");
  expect(screen.queryByRole("list", { name: "Refinements in progress" })).toBeNull();
});

test("statusPollsFastOnlyWhileRunning", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    let reads = 0;
    let current: Schemas["RunningRefinement"][] = [running(1)];
    server.use(
      http.get("*/api/v1/refine/status", () => {
        reads += 1;
        return HttpResponse.json({
          available: true,
          default_language: "Japanese",
          default_backend: "claude",
          backends: [
            { name: "claude", available: true },
            { name: "codex", available: true },
          ],
          model: null,
          running: current,
        } satisfies Schemas["RefineStatus"]);
      }),
    );
    function Harness() {
      useRefineStatus();
      return null;
    }
    renderWithProviders(<Harness />);
    await vi.waitFor(() => expect(reads).toBe(1));

    await vi.advanceTimersByTimeAsync(3000);
    await vi.waitFor(() => expect(reads).toBe(2));

    current = [];
    await vi.advanceTimersByTimeAsync(3000);
    await vi.waitFor(() => expect(reads).toBe(3));
    await vi.advanceTimersByTimeAsync(29_000);
    expect(reads).toBe(3);
    await vi.advanceTimersByTimeAsync(1000);
    await vi.waitFor(() => expect(reads).toBe(4));
  } finally {
    vi.useRealTimers();
  }
});

test("indicatorRowStopsItsRun", async () => {
  const user = userEvent.setup();
  serveStatus([running(1), running(2, { queued: true })]);
  const stopped: string[] = [];
  server.use(
    http.post("*/api/v1/tasks/:id/refinements/:rid/stop", ({ params }) => {
      stopped.push(`${String(params.id)} ${String(params.rid)}`);
      return HttpResponse.json({});
    }),
  );
  const rendered = renderWithProviders(<RefineIndicator variant="rail" />, { route: "/p/FUDA" });

  await user.click(await screen.findByRole("button", { name: "1 refining, 1 waiting" }));
  await user.click(screen.getByRole("button", { name: "Stop refining MOD-2" }));

  await waitFor(() => expect(stopped).toEqual(["MOD-2 01REF2"]));
  // Stopping does not open the task.
  if (!("router" in rendered)) throw new Error("expected a router");
  expect(rendered.router.state.location.pathname).toBe("/p/FUDA");
});
