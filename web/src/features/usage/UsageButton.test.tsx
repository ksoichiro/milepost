import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { UsageButton } from "./UsageButton";

function limit(utilization: number) {
  const resets = new Date(Date.now() + 3_600_000).toISOString();
  return {
    five_hour: { utilization, resets_at: resets, status: "allowed" },
    seven_day: { utilization: 0.1, resets_at: resets, status: "allowed" },
    received_at: new Date().toISOString(),
  };
}

// Only the two fields the badge reads; the rest of Settings does not matter here.
function settingsWith(nextBackend: string, agentBackend: string | null = null) {
  return http.get("*/api/v1/settings", () =>
    HttpResponse.json({
      agent_backend: agentBackend,
      agent_backend_default: null,
      agent_auto_start_status: { backend: nextBackend },
    }),
  );
}

test("showsTheRecordedValuesWithoutOpeningAndNeverRefreshes", async () => {
  let refreshes = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.5) : limit(0.3),
      ),
    ),
    http.post("*/api/v1/agent-sessions/rate-limit/refresh", () => {
      refreshes++;
      return HttpResponse.json(limit(0.9));
    }),
  );
  renderWithProviders(<UsageButton className="x">Usage</UsageButton>);
  const glance = await screen.findByTestId("usage-glance");
  // 5h only, with the % sign: the rail is narrow and short.
  expect(await within(glance).findByText("30%")).toBeInTheDocument();
  expect(within(glance).getByText("50%")).toBeInTheDocument();
  expect(glance).not.toHaveTextContent("7d");
  // The reset time of each 5h window, one per backend. Only the shape is checked:
  // the mocked times are computed per request and could straddle a minute.
  expect(within(glance).getAllByText(/^\d{2}:\d{2}$/)).toHaveLength(2);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(refreshes).toBe(0);
});

test("showsADashForAWindowWithoutAValue", async () => {
  renderWithProviders(<UsageButton className="x">Usage</UsageButton>);
  const glance = await screen.findByTestId("usage-glance");
  await waitFor(() => expect(within(glance).getAllByText("—")).toHaveLength(2));
});

test("badgeShowsTheFiveHourValueOfTheNextAutoStartBackend", async () => {
  server.use(
    settingsWith("codex"),
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.5) : limit(0.3),
      ),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  expect(screen.queryByTestId("usage-glance")).not.toBeInTheDocument();
  const badge = await screen.findByTestId("usage-badge");
  await waitFor(() => expect(badge).toHaveTextContent("50"));
});

test("badgeFallsBackToTheAgentBackendSettingWhenAutoStartHasNone", async () => {
  server.use(
    settingsWith("", "codex"),
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.5) : limit(0.3),
      ),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  await waitFor(() => expect(screen.getByTestId("usage-badge")).toHaveTextContent("50"));
});

test("badgeFallsBackToClaudeWhenNothingIsSet", async () => {
  server.use(
    settingsWith(""),
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.5) : limit(0.3),
      ),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  await waitFor(() => expect(screen.getByTestId("usage-badge")).toHaveTextContent("30"));
});

test("refreshReplacesTheShownValues", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.5) : limit(0.3),
      ),
    ),
    http.post("*/api/v1/agent-sessions/rate-limit/refresh", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.55) : limit(0.92),
      ),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  const popover = await screen.findByRole("dialog");
  expect(await within(popover).findByText("30%")).toBeInTheDocument();
  await userEvent.click(within(popover).getByRole("button", { name: "Refresh" }));
  expect(await within(popover).findByText("92%")).toBeInTheDocument();
  expect(within(popover).getByText("55%")).toBeInTheDocument();
});

test("showsTheReasonARefreshFailed", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () => HttpResponse.json(limit(0.3))),
    http.post("*/api/v1/agent-sessions/rate-limit/refresh", ({ request }) =>
      new URL(request.url).searchParams.get("backend") === "codex"
        ? HttpResponse.json(
            { title: "Bad Gateway", detail: "codex is not signed in" },
            { status: 502 },
          )
        : HttpResponse.json(limit(0.4)),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  const popover = await screen.findByRole("dialog");
  await userEvent.click(await within(popover).findByRole("button", { name: "Refresh" }));
  expect(await within(popover).findByRole("alert")).toHaveTextContent(/not signed in/);
  expect(await within(popover).findByText("40%")).toBeInTheDocument();
});
