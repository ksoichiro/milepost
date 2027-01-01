import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { AgentEvent } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { UsageMeters } from "./UsageMeters";

const events = [
  {
    seq: 1,
    type: "assistant",
    source: "claude",
    payload: { message: { model: "m", usage: { input_tokens: 40_000 } } },
  },
  {
    seq: 2,
    type: "result/success",
    source: "claude",
    payload: { modelUsage: { m: { contextWindow: 1_000_000 } } },
  },
] as AgentEvent[];

function reply(resetsAt: Date) {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({
        five_hour: { utilization: 0.92, resets_at: resetsAt.toISOString() },
        seven_day: { utilization: 0.41, resets_at: resetsAt.toISOString() },
        received_at: new Date().toISOString(),
      }),
    ),
  );
}

beforeEach(() => {
  // Only the clock is faked, so msw and Radix keep their real timers.
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"], shouldAdvanceTime: true });
});

afterEach(() => {
  vi.useRealTimers();
});

test("showsThreeMeters", async () => {
  const now = new Date();
  reply(new Date(now.getTime() + 3_600_000));
  renderWithProviders(<UsageMeters events={events} backend="claude" runnerId="local" />);
  expect(await screen.findByText("5h 92%")).toBeInTheDocument();
  expect(screen.getByText("Ctx 4%")).toBeInTheDocument();
  expect(screen.getByText("7d 41%")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: /5h 92%/ })).toHaveAttribute("data-level", "danger");
  expect(screen.getByRole("button", { name: /Ctx 4%.*40,000 \/ 1,000,000 tokens/ })).toBeVisible();
});

test("contextMeterLevelFollowsPercent", () => {
  const big = [
    { ...events[0], payload: { message: { model: "m", usage: { input_tokens: 750_000 } } } },
    events[1],
  ] as AgentEvent[];
  renderWithProviders(<UsageMeters events={big} backend="claude" runnerId="local" />);
  expect(screen.getByRole("button", { name: /Ctx 75%/ })).toHaveAttribute("data-level", "warn");
});

test("clickingAMeterOpensItsDetail", async () => {
  vi.setSystemTime(new Date(2026, 10, 1, 12, 0));
  reply(new Date(2026, 10, 1, 14, 0));
  renderWithProviders(<UsageMeters events={events} backend="claude" runnerId="local" />);
  const meter = await screen.findByRole("button", { name: /5h 92%/ });
  await userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) }).click(meter);
  expect(await screen.findByText(/Resets 14:00/)).toBeInTheDocument();
});

test("planMeterGoesStaleWithoutARefetch", async () => {
  vi.setSystemTime(new Date(2026, 10, 1, 12, 0));
  let calls = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () => {
      // The 60 s poll fires too under fake timers. Failing it keeps the old data,
      // so "5h —" can only come from the ticker, not from a newer response.
      if (++calls > 1) return new HttpResponse(null, { status: 500 });
      return HttpResponse.json({
        five_hour: { utilization: 0.92, resets_at: new Date(2026, 10, 1, 12, 1).toISOString() },
        seven_day: null,
        received_at: new Date(2026, 10, 1, 12, 0).toISOString(),
      });
    }),
  );
  renderWithProviders(<UsageMeters events={events} backend="claude" runnerId="local" />);
  expect(await screen.findByText("5h 92%")).toBeInTheDocument();
  act(() => {
    vi.advanceTimersByTime(61_000);
  });
  await waitFor(() => expect(screen.getByText("5h —")).toBeInTheDocument());
});

test("asksForTheBackendOfItsSession", async () => {
  const seen: (string | null)[] = [];
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) => {
      const backend = new URL(request.url).searchParams.get("backend");
      seen.push(backend);
      const used = backend === "codex" ? 0.19 : 0.92;
      const at = new Date(Date.now() + 3_600_000).toISOString();
      return HttpResponse.json({
        five_hour: { utilization: used, resets_at: at },
        seven_day: { utilization: 0.04, resets_at: at },
        received_at: new Date().toISOString(),
      });
    }),
  );
  renderWithProviders(<UsageMeters events={events} backend="codex" runnerId="local" />);
  expect(await screen.findByText("5h 19%")).toBeInTheDocument();
  expect(seen).toEqual(["codex"]);
});
