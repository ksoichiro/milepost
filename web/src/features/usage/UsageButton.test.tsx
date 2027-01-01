import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { projectRunner, runner } from "../../test/runners";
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

const tools = (...found: string[]) => ({
  tools: Object.fromEntries(found.map((name) => [name, { found: true }])),
});

// The usage of each "<runner ID>/<backend>", and the refreshes that were asked.
function serveRunnerUsage(values: Record<string, number>, refreshed: Record<string, number>) {
  const asked: string[] = [];
  const key = (request: Request) => {
    const query = new URL(request.url).searchParams;
    return `${query.get("runner_id")}/${query.get("backend")}`;
  };
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) => {
      const value = values[key(request)];
      return HttpResponse.json(
        value === undefined
          ? { five_hour: null, seven_day: null, received_at: null }
          : limit(value),
      );
    }),
    http.post("*/api/v1/agent-sessions/rate-limit/refresh", ({ request }) => {
      asked.push(key(request));
      const value = refreshed[key(request)];
      return value === undefined
        ? HttpResponse.json({ title: "Bad Gateway", detail: "no answer from it" }, { status: 502 })
        : HttpResponse.json(limit(value));
    }),
  );
  return asked;
}

test("popoverShowsEveryRunnerAndRefreshesTheOnlineOnes", async () => {
  server.use(
    http.get("*/api/v1/runners", () =>
      HttpResponse.json([
        runner("local", { capabilities: {} }),
        runner("studio", { capabilities: tools("claude", "codex") }),
        runner("attic", { capabilities: tools("claude"), status: "offline", online: false }),
      ]),
    ),
  );
  const asked = serveRunnerUsage(
    { "id-studio/claude": 0.3, "id-studio/codex": 0.5, "id-attic/claude": 0.7 },
    { "id-studio/claude": 0.35 },
  );
  renderWithProviders(<UsageButton className="x" />);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  const popover = await screen.findByRole("dialog");
  const studio = await within(popover).findByRole("region", { name: "studio" });
  const attic = within(popover).getByRole("region", { name: "attic" });
  const local = within(popover).getByRole("region", { name: "This server" });
  expect(await within(studio).findByText("30%")).toBeInTheDocument();
  expect(await within(studio).findByText("50%")).toBeInTheDocument();
  expect(await within(attic).findByText("70%")).toBeInTheDocument();
  expect(attic).toHaveTextContent("Offline");
  expect(attic).toHaveTextContent("Codex not found on this machine");
  expect(local).toHaveTextContent("Claude Code and Codex not found on this machine");

  await userEvent.click(within(popover).getByRole("button", { name: "Refresh" }));
  expect(await within(studio).findByText("35%")).toBeInTheDocument();
  // A backend that fails leaves its value and the others alone.
  expect(await within(studio).findByRole("alert")).toHaveTextContent("no answer from it");
  expect(within(studio).getByText("50%")).toBeInTheDocument();
  expect(within(attic).getByText("70%")).toBeInTheDocument();
  expect(asked.toSorted()).toEqual(["id-studio/claude", "id-studio/codex"]);
});

test("popoverNamesNoRunnerWhenThereIsOnlyThisServer", async () => {
  server.use(http.get("*/api/v1/runners", () => HttpResponse.json([runner("local")])));
  const asked = serveRunnerUsage(
    { "local/claude": 0.3 },
    { "local/claude": 0.4, "local/codex": 0.6 },
  );
  renderWithProviders(<UsageButton className="x" />);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  const popover = await screen.findByRole("dialog");
  expect(await within(popover).findByText("30%")).toBeInTheDocument();
  expect(popover).not.toHaveTextContent("This server");
  await userEvent.click(within(popover).getByRole("button", { name: "Refresh" }));
  expect(await within(popover).findByText("60%")).toBeInTheDocument();
  expect(asked.toSorted()).toEqual(["local/claude", "local/codex"]);
});

test("theAlwaysVisibleValuesAreOfTheFirstOnlineDefaultRunner", async () => {
  server.use(
    settingsWith("codex"),
    http.get("*/api/v1/runner-defaults", () =>
      HttpResponse.json([
        projectRunner("attic", { status: "offline" }),
        projectRunner("studio"),
        projectRunner("local"),
      ]),
    ),
  );
  serveRunnerUsage(
    {
      "local/claude": 0.9,
      "local/codex": 0.91,
      "id-attic/codex": 0.8,
      "id-studio/claude": 0.3,
      "id-studio/codex": 0.5,
    },
    {},
  );
  renderWithProviders(<UsageButton className="x">Usage</UsageButton>);
  const glance = await screen.findByTestId("usage-glance");
  expect(await within(glance).findByText("30%")).toBeInTheDocument();
  expect(await within(glance).findByText("50%")).toBeInTheDocument();
  expect(screen.getByTestId("usage-badge")).toHaveTextContent("50");
  expect(screen.getByTestId("usage-badge")).toHaveAttribute("title", "Codex 5h on studio");
});
