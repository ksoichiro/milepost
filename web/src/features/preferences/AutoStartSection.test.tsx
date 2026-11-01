import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { appUrl } from "../../lib/base";
import { autoStartFixture, noAgentDefaults, projects } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AutoStartSection } from "./AutoStartSection";

type Schemas = components["schemas"];

// Instants in the fixture's server zone (UTC), so the expected HH:MM does not
// depend on the runner's zone.
function at(hour: number, minute: number, day = 2): string {
  return new Date(Date.UTC(2026, 10, day, hour, minute)).toISOString();
}

function stored(
  settings: Partial<Schemas["AutoStartSettings"]>,
  status: Partial<Schemas["AutoStartStatus"]> = {},
) {
  server.use(
    http.get("*/api/v1/settings", () =>
      HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        refine_check_model: null,
        refine_check_model_default: "haiku",
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        pr_watch_minutes: 30,
        ...noAgentDefaults,
        agent_auto_start: { ...autoStartFixture.agent_auto_start, ...settings },
        agent_auto_start_status: { ...autoStartFixture.agent_auto_start_status, ...status },
      } satisfies Schemas["Settings"]),
    ),
  );
}

test("togglesAndAddsAndRemovesWindows", async () => {
  const user = userEvent.setup();
  renderWithProviders(<AutoStartSection />);

  const toggle = await screen.findByRole("checkbox", {
    name: "Start agents on Todo tasks automatically",
  });
  expect(toggle).not.toBeChecked();
  await user.click(toggle);
  expect(toggle).toBeChecked();

  await user.click(screen.getByRole("button", { name: "Add window" }));
  const row = screen.getByRole("group", { name: "Window 1" });
  for (const day of ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]) {
    expect(within(row).getByRole("checkbox", { name: day })).toBeInTheDocument();
  }
  expect(within(row).getByLabelText("Start")).toHaveAttribute("type", "time");
  expect(within(row).getByLabelText("End")).toHaveAttribute("type", "time");

  await user.click(within(row).getByRole("button", { name: "Remove window" }));
  expect(screen.queryByRole("group", { name: "Window 1" })).toBeNull();
});

test("projectWithoutRepositoryPathIsDisabled", async () => {
  const withRepo = { ...projects[0], repo_path: "/repo/mod" };
  server.use(http.get("*/api/v1/projects", () => HttpResponse.json([withRepo, projects[1]])));
  renderWithProviders(<AutoStartSection />);

  expect(await screen.findByRole("checkbox", { name: /MOD/ })).toBeEnabled();
  expect(screen.getByRole("checkbox", { name: /FUDA.*No repository path/ })).toBeDisabled();
});

test("saveSendsTheWholeObject", async () => {
  const user = userEvent.setup();
  const withRepo = { ...projects[0], repo_path: "/repo/mod" };
  let body: { agent_auto_start?: Schemas["AutoStartSettings"] } = {};
  server.use(
    http.get("*/api/v1/projects", () => HttpResponse.json([withRepo, projects[1]])),
    http.patch("*/api/v1/settings", async ({ request }) => {
      body = (await request.json()) as typeof body;
      return HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        refine_check_model: null,
        refine_check_model_default: "haiku",
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        pr_watch_minutes: 30,
        ...noAgentDefaults,
        ...autoStartFixture,
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<AutoStartSection />);

  await user.click(
    await screen.findByRole("checkbox", { name: "Start agents on Todo tasks automatically" }),
  );
  await user.click(screen.getByRole("button", { name: "Add window" }));
  await user.click(await screen.findByRole("checkbox", { name: /MOD/ }));
  await user.click(screen.getByRole("button", { name: "Save auto start" }));

  await waitFor(() => expect(body.agent_auto_start).toBeDefined());
  expect(body.agent_auto_start).toEqual({
    ...autoStartFixture.agent_auto_start,
    enabled: true,
    windows: [
      { days: ["mon", "tue", "wed", "thu", "fri", "sat", "sun"], start: "01:00", end: "06:00" },
    ],
    project_ids: ["01PROJMOD"],
    app_url: appUrl("/"),
  });
});

test("serverMessageIsShown", async () => {
  const user = userEvent.setup();
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "prompt is blank" },
        {
          status: 422,
        },
      ),
    ),
  );
  renderWithProviders(<AutoStartSection />);

  await user.click(await screen.findByRole("button", { name: "Save auto start" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("prompt is blank");
});

test.each([
  [
    { state: "active", until: at(6, 0), working: 1, max_working: 2 },
    "Active until 06:00, 1 of 2 working",
  ],
  [
    { state: "stopped", until: at(6, 0), reason: "usage limit reached" },
    "Stopped until 06:00: usage limit reached",
  ],
  [{ state: "waiting", next: at(1, 0) }, "Next window: Mon 01:00"],
  [{ state: "waiting", next: null }, "No window set"],
  [
    { state: "unavailable", reason: "claude is missing" },
    "Agent sessions are not available: claude is missing",
  ],
  [{ state: "off" }, "Off"],
] as const)("statusLine %#", async (status, text) => {
  stored({}, status);
  renderWithProviders(<AutoStartSection />);

  expect(await screen.findByText(text)).toBeInTheDocument();
});

test("statusTimesUseTheServerOffsetNotTheBrowserZone", async () => {
  stored(
    {},
    {
      state: "active",
      until: "2026-11-02T21:00:00Z",
      working: 0,
      max_working: 1,
      time_zone: "JST",
      utc_offset_minutes: 540,
    },
  );
  renderWithProviders(<AutoStartSection />);

  expect(await screen.findByText("Active until 06:00, 0 of 1 working")).toBeInTheDocument();
});

test("waitingTimeUsesTheServerOffsetWeekday", async () => {
  stored({}, { state: "waiting", next: "2026-11-02T16:00:00Z", utc_offset_minutes: 540 });
  renderWithProviders(<AutoStartSection />);

  expect(await screen.findByText("Next window: Tue 01:00")).toBeInTheDocument();
});

test.each([
  [
    { time_zone: "JST", utc_offset_minutes: 540 },
    "Times are in the server's time zone: JST (UTC+09:00).",
  ],
  [{ time_zone: "", utc_offset_minutes: -330 }, "Times are in the server's time zone: UTC-05:30."],
  [
    { time_zone: "UTC", utc_offset_minutes: 0 },
    "Times are in the server's time zone: UTC (UTC+00:00).",
  ],
] as const)("timeZoneNote %#", async (status, text) => {
  stored({}, status);
  renderWithProviders(<AutoStartSection />);

  expect(await screen.findByText(text)).toBeInTheDocument();
});

test("newWindowStartsWithEveryDayAndTheOvernightHours", async () => {
  const user = userEvent.setup();
  renderWithProviders(<AutoStartSection />);

  await user.click(await screen.findByRole("button", { name: "Add window" }));

  const row = screen.getByRole("group", { name: "Window 1" });
  for (const day of ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]) {
    expect(within(row).getByRole("checkbox", { name: day })).toBeChecked();
  }
  expect(within(row).getByLabelText("Start")).toHaveValue("01:00");
  expect(within(row).getByLabelText("End")).toHaveValue("06:00");
});

test("maxWorkingReadsAsASentence", async () => {
  renderWithProviders(<AutoStartSection />);

  expect(
    await screen.findByRole("spinbutton", { name: /^At most .*agents working at once$/ }),
  ).toHaveValue(1);
});

test("stoppedWithoutAnEndOmitsUntil", async () => {
  stored({}, { state: "stopped", until: null, reason: "usage limit reached" });
  renderWithProviders(<AutoStartSection />);

  expect(await screen.findByText("Stopped: usage limit reached")).toBeInTheDocument();
});
