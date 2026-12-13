import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { ToastHost } from "../../components/Toast";
import { appUrl } from "../../lib/base";
import { selectOption } from "../../test/select";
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
        refine_light_model: null,
        refine_light_model_default: "haiku",
        refine_codex_light_model: null,
        refine_codex_light_model_default: "",
        refine_codex_model: null,
        refine_codex_model_default: null,
        refine_codex_check_model: null,
        refine_codex_check_model_default: null,
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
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
  expect(within(row).getByLabelText("Start")).toHaveAttribute("aria-haspopup", "dialog");
  expect(within(row).getByLabelText("End")).toHaveAttribute("aria-haspopup", "dialog");

  await user.click(within(row).getByRole("button", { name: "Remove window" }));
  expect(screen.queryByRole("group", { name: "Window 1" })).toBeNull();
});

test("projectsAreChosenInSettingsNotHere", async () => {
  renderWithProviders(<AutoStartSection />);
  expect(
    await screen.findByText(/Choose the projects in the Settings of each project/),
  ).toBeInTheDocument();
  expect(screen.queryByRole("group", { name: "Projects" })).toBeNull();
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
        refine_light_model: null,
        refine_light_model_default: "haiku",
        refine_codex_light_model: null,
        refine_codex_light_model_default: "",
        refine_codex_model: null,
        refine_codex_model_default: null,
        refine_codex_check_model: null,
        refine_codex_check_model_default: null,
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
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
  await user.click(screen.getByRole("button", { name: "Save auto start" }));

  await waitFor(() => expect(body.agent_auto_start).toBeDefined());
  expect(body.agent_auto_start).toEqual({
    ...autoStartFixture.agent_auto_start,
    enabled: true,
    windows: [
      { days: ["mon", "tue", "wed", "thu", "fri", "sat", "sun"], start: "01:00", end: "06:00" },
    ],
    app_url: appUrl("/"),
  });
});

test("serverMessageIsShown", async () => {
  const user = userEvent.setup();
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "max_working is out of range" },
        {
          status: 422,
        },
      ),
    ),
  );
  renderWithProviders(<AutoStartSection />);

  await user.click(await screen.findByRole("button", { name: "Save auto start" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("max_working is out of range");
});

test.each([
  [
    { state: "active", until: at(6, 0), working: 1, reserved: 1, max_working: 2 },
    "Active until 06:00, 1 of 2 working, 1 reserved for auto resume",
  ],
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
  expect(within(row).getByLabelText("Start")).toHaveTextContent("01:00");
  expect(within(row).getByLabelText("End")).toHaveTextContent("06:00");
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

const override = (mode: "on" | "off"): Schemas["AutoStartOverride"] => ({
  mode,
  since: at(9, 0),
  until: at(15, 0),
});

test("showsAManualOverrideInTheStatusLine", async () => {
  stored(
    {},
    { state: "active", override: override("on"), until: at(15, 0), working: 1, max_working: 2 },
  );
  renderWithProviders(<AutoStartSection />);
  expect(await screen.findByText("Manually on until 15:00, 1 of 2 working")).toBeInTheDocument();

  stored({}, { state: "off", override: override("off"), until: at(15, 0) });
  renderWithProviders(<AutoStartSection />);
  expect(await screen.findByText("Manually off until 15:00")).toBeInTheDocument();
});

test("turnsAutoStartOnOrOffForTheHoursTyped", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.put("*/api/v1/agent-auto-start/override", async ({ request }) => {
      const body = (await request.json()) as Schemas["SetAutoStartOverrideInput"];
      bodies.push(body);
      return HttpResponse.json({ ...override(body.mode) });
    }),
  );
  const view = renderWithProviders(
    <>
      <AutoStartSection />
      <ToastHost />
    </>,
  );

  await user.click(await screen.findByRole("button", { name: "Turn on for 8 hours" }));
  await waitFor(() => expect(bodies).toEqual([{ mode: "on", hours: 8 }]));
  expect(await screen.findByText("Agent auto start is on until 15:00")).toBeInTheDocument();

  const hours = screen.getByLabelText(/Manual on or off for/);
  await user.clear(hours);
  await user.type(hours, "1");
  await user.click(screen.getByRole("button", { name: "Turn off for 1 hour" }));
  await waitFor(() =>
    expect(bodies).toEqual([
      { mode: "on", hours: 8 },
      { mode: "off", hours: 1 },
    ]),
  );
  expect(await screen.findByText("Agent auto start is off until 15:00")).toBeInTheDocument();
  view.unmount();
  renderWithProviders(<AutoStartSection />);
  expect(await screen.findByLabelText(/Manual on or off for/)).toHaveValue(1);
});

test("editingAndFailedRequestsDoNotReplaceSavedHours", async () => {
  const user = userEvent.setup();
  localStorage.setItem("milepost.preferences.v1", JSON.stringify({ autoStartOverrideHours: 3 }));
  server.use(
    http.put("*/api/v1/agent-auto-start/override", () =>
      HttpResponse.json({ title: "Server error", status: 500 }, { status: 500 }),
    ),
  );
  const view = renderWithProviders(<AutoStartSection />);
  const hours = await screen.findByLabelText(/Manual on or off for/);
  expect(hours).toHaveValue(3);
  await user.clear(hours);
  await user.type(hours, "5");
  await user.click(screen.getByRole("button", { name: "Turn on for 5 hours" }));
  await screen.findByRole("alert");
  view.unmount();
  renderWithProviders(<AutoStartSection />);
  expect(await screen.findByLabelText(/Manual on or off for/)).toHaveValue(3);
});

test("refusesHoursOutsideOneToTwentyFour", async () => {
  const user = userEvent.setup();
  renderWithProviders(<AutoStartSection />);
  const hours = await screen.findByLabelText(/Manual on or off for/);
  for (const bad of ["0", "25", "", "2.5"]) {
    await user.clear(hours);
    if (bad !== "") await user.type(hours, bad);
    expect(screen.getByRole("button", { name: "Turn on for N hours" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Turn off for N hours" })).toBeDisabled();
  }
  await user.clear(hours);
  await user.type(hours, "24");
  expect(screen.getByRole("button", { name: "Turn on for 24 hours" })).toBeEnabled();
});

test("clearsTheManualSettingOnlyWhileOneLasts", async () => {
  const user = userEvent.setup();
  renderWithProviders(<AutoStartSection />);
  await screen.findByRole("button", { name: "Turn on for 8 hours" });
  expect(screen.queryByRole("button", { name: "Clear manual setting" })).not.toBeInTheDocument();

  let cleared = 0;
  server.use(
    http.delete("*/api/v1/agent-auto-start/override", () => {
      cleared += 1;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  stored({}, { state: "active", override: override("on"), until: at(15, 0) });
  renderWithProviders(
    <>
      <AutoStartSection />
      <ToastHost />
    </>,
  );
  await user.click(await screen.findByRole("button", { name: "Clear manual setting" }));
  await waitFor(() => expect(cleared).toBe(1));
  expect(await screen.findByText("Manual auto start setting cleared")).toBeInTheDocument();
});

test("hoursInputDoesNotSubmitTheSettingsForm", async () => {
  const user = userEvent.setup();
  let patched = 0;
  server.use(
    http.patch("*/api/v1/settings", () => {
      patched += 1;
      return HttpResponse.json({});
    }),
  );
  renderWithProviders(<AutoStartSection />);
  const hours = await screen.findByLabelText(/Manual on or off for/);
  await user.type(hours, "{Enter}");
  expect(patched).toBe(0);
});

test("hasNoPromptFieldAndNamesTheLaunchTemplate", async () => {
  stored({});
  renderWithProviders(<AutoStartSection />);

  await screen.findByRole("button", { name: "Save auto start" });
  expect(screen.queryByLabelText("Prompt")).not.toBeInTheDocument();
  expect(screen.getByText(/use the Launch template of the project/)).toBeInTheDocument();
});

test("switchingToCodexOffersItsChoicesAndResetsTheRest", async () => {
  const user = userEvent.setup();
  stored({ model: "opus", effort: "high", permission_mode: "plan" });
  let body: { agent_auto_start?: Schemas["AutoStartSettings"] } = {};
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      body = (await request.json()) as typeof body;
      return HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        refine_check_model: null,
        refine_check_model_default: "haiku",
        refine_light_model: null,
        refine_light_model_default: "haiku",
        refine_codex_light_model: null,
        refine_codex_light_model_default: "",
        refine_codex_model: null,
        refine_codex_model_default: null,
        refine_codex_check_model: null,
        refine_codex_check_model_default: null,
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
        ...noAgentDefaults,
        ...autoStartFixture,
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<AutoStartSection />);

  const backend = await screen.findByLabelText("Backend");
  expect(backend).toHaveAttribute("data-value", "claude");
  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "opus");
  await selectOption(user, backend, "codex");

  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "");
  expect(screen.getByLabelText("Effort")).toHaveAttribute("data-value", "");
  expect(screen.getByLabelText("Mode")).toHaveAttribute("data-value", "workspace-write");
  await user.click(screen.getByLabelText("Model"));
  expect(screen.queryByRole("option", { name: "opus" })).toBeNull();
  await user.keyboard("{Escape}");
  await selectOption(user, screen.getByLabelText("Model"), "gpt-5.5");
  await user.click(screen.getByRole("button", { name: "Save auto start" }));

  await waitFor(() => expect(body.agent_auto_start).toBeDefined());
  expect(body.agent_auto_start).toMatchObject({
    backend: "codex",
    model: "gpt-5.5",
    effort: "",
    permission_mode: "workspace-write",
  });

  await selectOption(user, screen.getByLabelText("Backend"), "claude");
  expect(screen.getByLabelText("Mode")).toHaveAttribute("data-value", "auto");
  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "");
});

test("addsEditsAndRemovesAFallbackBackend", async () => {
  const user = userEvent.setup();
  let body: Schemas["UpdateSettingsInput"] = {};
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      body = (await request.json()) as Schemas["UpdateSettingsInput"];
      return HttpResponse.json({ ...autoStartFixture, ...noAgentDefaults } as never);
    }),
  );
  renderWithProviders(<AutoStartSection />);

  await user.click(await screen.findByRole("button", { name: "Add fallback backend" }));
  const row = screen.getByRole("group", { name: "Fallback 1" });
  // Claude Code is the first backend, so Codex is the one on offer.
  expect(within(row).getByLabelText("Fallback 1 backend")).toHaveAttribute("data-value", "codex");
  expect(within(row).getByLabelText("Fallback 1 mode")).toHaveAttribute(
    "data-value",
    "workspace-write",
  );
  // Both backends are in use now.
  expect(screen.queryByRole("button", { name: "Add fallback backend" })).toBeNull();

  await selectOption(user, within(row).getByLabelText("Fallback 1 model"), "gpt-5.5");
  await user.click(screen.getByRole("button", { name: "Save auto start" }));
  await waitFor(() => expect(body.agent_auto_start).toBeDefined());
  expect(body.agent_auto_start?.fallbacks).toEqual([
    { backend: "codex", model: "gpt-5.5", effort: "", permission_mode: "workspace-write" },
  ]);

  await user.click(within(row).getByRole("button", { name: "Remove fallback 1" }));
  expect(screen.queryByRole("group", { name: "Fallback 1" })).toBeNull();
  expect(screen.getByRole("button", { name: "Add fallback backend" })).toBeInTheDocument();
});

test("showsTheBackendInUseWhileTheFirstIsAtItsLimit", async () => {
  stored(
    { enabled: true, windows: [{ days: ["mon"], start: "01:00", end: "06:00" }] },
    {
      state: "active",
      until: at(6, 0),
      working: 0,
      backend: "codex",
      reason: "Claude Code usage limit reached, using Codex",
    },
  );
  renderWithProviders(<AutoStartSection />);
  expect(
    await screen.findByText(
      "Active until 06:00, 0 of 1 working, Claude Code usage limit reached, using Codex",
    ),
  ).toBeInTheDocument();
});
