import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { selectOption } from "../../test/select";
import { markNetworkError, markNetworkOk } from "../../lib/online";
import { autoStartFixture, noAgentDefaults } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { ServerSection } from "./ServerSection";

type Schemas = components["schemas"];

afterEach(() => {
  vi.restoreAllMocks();
  markNetworkOk();
});

// A field stays disabled until the first settings fetch lands, so wait for it
// before typing.
async function findField(name: string) {
  const field = await screen.findByLabelText(name);
  await waitFor(() => expect(field).toBeEnabled());
  return field;
}

function settingsBody(
  model: string | null,
  modelDefault: string | null,
  extra: Partial<Schemas["Settings"]> = {},
): Schemas["Settings"] {
  return {
    refine_model: model,
    refine_model_default: modelDefault,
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
    ...autoStartFixture,
    ...noAgentDefaults,
    ...extra,
  };
}

function settings(model: string | null, modelDefault: string | null) {
  server.use(
    http.get("*/api/v1/settings", () => HttpResponse.json(settingsBody(model, modelDefault))),
  );
}

test("showsTheStoredValue", async () => {
  settings("opus", "sonnet");
  renderWithProviders(<ServerSection />);

  await waitFor(() =>
    expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("opus"),
  );
});

test("placeholderNamesTheDefault", async () => {
  settings(null, "sonnet");
  renderWithProviders(<ServerSection />);

  expect(await screen.findByPlaceholderText("sonnet (default)")).toBeInTheDocument();
});

test("placeholderFallsBackToClaudeCodeDefault", async () => {
  settings(null, null);
  renderWithProviders(<ServerSection />);

  expect(await screen.findByPlaceholderText("Claude Code default")).toBeInTheDocument();
});

test("saveSendsTheModelAndShowsItAfterwards", async () => {
  const user = userEvent.setup();
  let stored: string | null = null;
  let bodies: unknown[] = [];
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  server.use(
    http.get("*/api/v1/settings", () =>
      HttpResponse.json({
        refine_model: stored,
        refine_model_default: null,
        launch_template_default: "Work on {id}.",
      }),
    ),
    http.patch("*/api/v1/settings", async ({ request }) => {
      const body = (await request.json()) as { refine_model: string };
      bodies = [...bodies, body];
      await gate;
      stored = body.refine_model;
      return HttpResponse.json({
        refine_model: stored,
        refine_model_default: null,
        launch_template_default: "Work on {id}.",
      });
    }),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "opus");
  await user.click(screen.getByRole("button", { name: "Save" }));

  const busy = await screen.findByRole("button", { name: "Checking…" });
  expect(busy).toBeDisabled();
  expect(bodies).toEqual([{ refine_model: "opus" }]);

  release();
  expect(await screen.findByRole("button", { name: "Save" })).toBeEnabled();
  expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("opus");
});

test("rejectedModelShowsTheMessageKeepsTheInputAndRaisesNoToast", async () => {
  const user = userEvent.setup();
  const detail =
    'Claude cannot use model "x". Check the name, or try an alias such as sonnet or opus.';
  const raise = vi.spyOn(toast, "error");
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({ title: "Unprocessable Entity", status: 422, detail }, { status: 422 }),
    ),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "x");
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(await screen.findByText(detail)).toBeInTheDocument();
  expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("x");
  expect(raise).not.toHaveBeenCalled();
});

test("clearingAndSavingSendsAnEmptyModel", async () => {
  const user = userEvent.setup();
  settings("opus", null);
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        launch_template_default: "Work on {id}.",
      });
    }),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Claude Code refine model");
  await waitFor(() => expect(input).toHaveValue("opus"));
  await user.clear(input);
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() => expect(bodies).toEqual([{ refine_model: "" }]));
});

test("enterSubmitsLikeSave", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({
        refine_model: "opus",
        refine_model_default: null,
        launch_template_default: "Work on {id}.",
      });
    }),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "opus{Enter}");

  await waitFor(() => expect(bodies).toEqual([{ refine_model: "opus" }]));
});

test("watchFieldShowsTheStoredValue", async () => {
  settings(null, null);
  renderWithProviders(<ServerSection />);

  await waitFor(() => expect(screen.getByLabelText("Pull request watch")).toHaveValue(30));
});

test("savingTheWatchTimeSendsOnlyThatFieldAndNeverShowsChecking", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const bodies: unknown[] = [];
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      await gate;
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
        pr_watch_minutes: 10,
        agent_events_retention_days: 90,
      });
    }),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Pull request watch");
  await waitFor(() => expect(input).toHaveValue(30));
  await user.clear(input);
  await user.type(input, "10");
  await user.click(screen.getByRole("button", { name: "Save watch time" }));

  await waitFor(() => expect(bodies).toEqual([{ pr_watch_minutes: 10 }]));
  expect(screen.queryByText("Checking…")).not.toBeInTheDocument();
  release();
});

test("savingTheRetentionSendsOnlyThatField", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ agent_events_retention_days: 30 });
    }),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Agent output retention");
  await waitFor(() => expect(input).toHaveValue(90));
  await user.clear(input);
  await user.type(input, "30");
  await user.click(screen.getByRole("button", { name: "Save retention" }));

  await waitFor(() => expect(bodies).toEqual([{ agent_events_retention_days: 30 }]));
});

test("anOutOfRangeWatchTimeShowsTheServersMessage", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const detail = "pull request watch time must be between 0 and 240 minutes";
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({ title: "Unprocessable Entity", status: 422, detail }, { status: 422 }),
    ),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Pull request watch");
  await waitFor(() => expect(input).toHaveValue(30));
  await user.clear(input);
  await user.type(input, "300");
  await user.click(screen.getByRole("button", { name: "Save watch time" }));

  expect(await screen.findByText(detail)).toBeInTheDocument();
});

test("unavailableRefineDisablesTheFormAndShowsTheReason", async () => {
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
  renderWithProviders(<ServerSection />);

  // The reason shows under each Claude refine model field.
  expect(await screen.findAllByText("claude not found at /x.")).toHaveLength(3);
  expect(screen.getByLabelText("Claude Code refine model")).toBeDisabled();
  expect(screen.getByLabelText("Claude Code refine lightweight model")).toBeDisabled();
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
});

function agentSettings(fields: Partial<Schemas["Settings"]>) {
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
        ...autoStartFixture,
        ...fields,
      } satisfies Schemas["Settings"]),
    ),
  );
}

test("agentDefaultsShowTheStoredValues", async () => {
  agentSettings({ agent_model: "opus", agent_effort: "high", agent_mode: "plan" });
  renderWithProviders(<ServerSection />);

  await waitFor(() =>
    expect(screen.getByLabelText("Claude Code model")).toHaveAttribute("data-value", "opus"),
  );
  expect(screen.getByLabelText("Claude Code effort")).toHaveAttribute("data-value", "high");
  expect(screen.getByLabelText("Claude Code mode")).toHaveAttribute("data-value", "plan");
  expect(screen.getByRole("heading", { name: "Claude Code", level: 4 })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Codex", level: 4 })).toBeInTheDocument();
});

test("agentDefaultsUnsetOptionNamesTheConfigValue", async () => {
  agentSettings({ agent_model_default: "sonnet", agent_mode_default: "manual" });
  renderWithProviders(<ServerSection />);

  const user = userEvent.setup();
  const model = await findField("Claude Code model");
  expect(model).toHaveAttribute("data-value", "");
  expect(model).toHaveTextContent("sonnet (config)");
  expect(screen.getByLabelText("Claude Code mode")).toHaveTextContent("manual (config)");
  // No config value for effort: the unset option is the Claude Code default.
  await user.click(screen.getByLabelText("Claude Code effort"));
  expect(screen.getByRole("option", { name: "Default" })).toHaveAttribute("data-value", "");
});

test("savingAgentDefaultsSendsAllThreeAndShowsChecking", async () => {
  const user = userEvent.setup();
  let bodies: unknown[] = [];
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  agentSettings({ agent_effort: "low" });
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies = [...bodies, await request.json()];
      await gate;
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
        agent_model: "opus",
        agent_effort: "low",
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<ServerSection />);

  await waitFor(() =>
    expect(screen.getByLabelText("Claude Code effort")).toHaveAttribute("data-value", "low"),
  );
  await selectOption(user, screen.getByLabelText("Claude Code model"), "opus");
  await user.click(screen.getByRole("button", { name: "Save agent defaults" }));

  expect(await screen.findByRole("button", { name: "Save agent defaults" })).toHaveTextContent(
    "Checking…",
  );
  expect(bodies).toEqual([
    {
      agent_backend: "",
      agent_model: "opus",
      agent_effort: "low",
      agent_mode: "",
      agent_codex_model: "",
      agent_codex_effort: "",
      agent_codex_mode: "",
    },
  ]);
  release();
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Save agent defaults" })).toHaveTextContent("Save"),
  );
});

test("aRejectedAgentModelShowsTheMessageAndKeepsTheChoice", async () => {
  const user = userEvent.setup();
  vi.spyOn(toast, "error");
  agentSettings({});
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json(
        { status: 422, title: "Unprocessable Entity", detail: 'Claude cannot use model "fable".' },
        { status: 422 },
      ),
    ),
  );
  renderWithProviders(<ServerSection />);

  await selectOption(user, await findField("Claude Code model"), "fable");
  await user.click(screen.getByRole("button", { name: "Save agent defaults" }));

  expect(await screen.findByRole("alert")).toHaveTextContent('Claude cannot use model "fable".');
  expect(screen.getByLabelText("Claude Code model")).toHaveAttribute("data-value", "fable");
});

test("refineCheckModelShowsThePlaceholderAndHint", async () => {
  renderWithProviders(<ServerSection />);

  expect(await screen.findByPlaceholderText("haiku (default)")).toBeInTheDocument();
  expect(
    screen.getByText(
      "Checks that each open question reads on its own. A small model such as haiku is enough.",
    ),
  ).toBeInTheDocument();
});

test("savingTheRefineCheckModelSendsOnlyThatField", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        refine_check_model: "sonnet",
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
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine check model"), "sonnet");
  await user.click(screen.getByRole("button", { name: "Save refine check model" }));

  await waitFor(() => expect(bodies).toEqual([{ refine_check_model: "sonnet" }]));
});

test("codexModelFieldsSaveTheirOwnKeys", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ title: "stop", status: 500 }, { status: 500 });
    }),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Codex refine model"), "gpt-5.5");
  await user.click(screen.getByRole("button", { name: "Save codex refine model" }));
  await waitFor(() => expect(bodies).toEqual([{ refine_codex_model: "gpt-5.5" }]));

  await user.type(screen.getByLabelText("Codex refine check model"), "gpt-5.4-mini");
  await user.click(screen.getByRole("button", { name: "Save codex refine check model" }));
  await waitFor(() =>
    expect(bodies).toEqual([
      { refine_codex_model: "gpt-5.5" },
      { refine_codex_check_model: "gpt-5.4-mini" },
    ]),
  );
});

test("codexModelFieldsAreDisabledWhenCodexIsMissing", async () => {
  server.use(
    http.get("*/api/v1/refine/status", () =>
      HttpResponse.json({
        available: true,
        default_language: "Japanese",
        default_backend: "claude",
        backends: [
          { name: "claude", available: true },
          { name: "codex", available: false, reason: "codex not found" },
        ],
        model: null,
        running: [],
      } satisfies Schemas["RefineStatus"]),
    ),
  );
  renderWithProviders(<ServerSection />);

  await waitFor(() => expect(screen.getByLabelText("Codex refine model")).toBeDisabled());
  await waitFor(() => expect(screen.getByLabelText("Claude Code refine model")).toBeEnabled());
});

test("rejectedCheckModelShowsTheMessageUnderItsFieldOnly", async () => {
  const user = userEvent.setup();
  const detail = 'Claude cannot use model "x". Check the name.';
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({ title: "Unprocessable Entity", status: 422, detail }, { status: 422 }),
    ),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine check model"), "x");
  await user.click(screen.getByRole("button", { name: "Save refine check model" }));

  expect(await screen.findByText(detail)).toBeInTheDocument();
  expect(screen.getAllByText(detail)).toHaveLength(1);
  expect(screen.getByLabelText("Claude Code refine check model")).toHaveValue("x");
  expect(screen.getByLabelText("Claude Code refine model").parentElement).not.toHaveTextContent(
    detail,
  );
});

test("unavailableRefineDisablesTheCheckModelField", async () => {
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
  renderWithProviders(<ServerSection />);

  await waitFor(() =>
    expect(screen.getByLabelText("Claude Code refine check model")).toBeDisabled(),
  );
  expect(screen.getByRole("button", { name: "Save refine check model" })).toBeDisabled();
  await waitFor(() => expect(screen.getAllByText("claude not found at /x.")).toHaveLength(3));
});

test("autoStartDelayShowsTheDefaultAsPlaceholder", async () => {
  settings(null, null);
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start delay");
  expect(input).toHaveValue("");
  await waitFor(() => expect(input).toHaveAttribute("placeholder", "5m (default)"));
});

test("savingTheAutoStartDelaySendsOnlyThatFieldAndNeverShowsChecking", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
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
        refine_auto_start_delay: "10m",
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
        ...autoStartFixture,
        ...noAgentDefaults,
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start delay");
  await user.type(input, "10m");
  await user.click(screen.getByRole("button", { name: "Save refine auto start delay" }));

  await waitFor(() => expect(bodies).toEqual([{ refine_auto_start_delay: "10m" }]));
  await waitFor(() => expect(input).toHaveValue("10m"));
  expect(screen.queryByText("Checking…")).not.toBeInTheDocument();
});

test("aTooShortAutoStartDelayShowsTheServersMessage", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const detail = 'auto start delay "30s" must be at least 1m';
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({ title: "Unprocessable Entity", status: 422, detail }, { status: 422 }),
    ),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start delay");
  await user.type(input, "30s");
  await user.click(screen.getByRole("button", { name: "Save refine auto start delay" }));

  expect(await screen.findByText(detail)).toBeInTheDocument();
});

test("autoStartLimitShowsTheDefaultAsPlaceholder", async () => {
  settings(null, null);
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start limit");
  expect(input).toHaveValue(null);
  await waitFor(() => expect(input).toHaveAttribute("placeholder", "1 (default)"));
});

test("savingTheAutoStartLimitSendsOnlyThatFieldAsANumber", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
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
        refine_auto_start_limit: 3,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
        ...autoStartFixture,
        ...noAgentDefaults,
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start limit");
  await user.type(input, "3");
  await user.click(screen.getByRole("button", { name: "Save refine auto start limit" }));

  await waitFor(() => expect(bodies).toEqual([{ refine_auto_start_limit: 3 }]));
  await waitFor(() => expect(input).toHaveValue(3));
});

test("clearingTheAutoStartLimitSendsZero", async () => {
  const user = userEvent.setup();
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
        refine_auto_start_limit: 4,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
        ...autoStartFixture,
        ...noAgentDefaults,
      } satisfies Schemas["Settings"]),
    ),
  );
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({}, { status: 200 });
    }),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start limit");
  await waitFor(() => expect(input).toHaveValue(4));
  await user.clear(input);
  await user.click(screen.getByRole("button", { name: "Save refine auto start limit" }));

  await waitFor(() => expect(bodies).toEqual([{ refine_auto_start_limit: 0 }]));
});

test("anOutOfRangeAutoStartLimitShowsTheServersMessage", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const detail = "auto start limit 99 must be between 1 and 20";
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({ title: "Unprocessable Entity", status: 422, detail }, { status: 422 }),
    ),
  );
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start limit");
  await user.type(input, "99");
  await user.click(screen.getByRole("button", { name: "Save refine auto start limit" }));

  expect(await screen.findByText(detail)).toBeInTheDocument();
});

test("autoResumeShowsTheEffectiveValueAndSavesTheChange", async () => {
  settings(null, null);
  let sent: unknown;
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      sent = await request.json();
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
        ...autoStartFixture,
        ...noAgentDefaults,
        agent_auto_resume: false,
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<ServerSection />);

  // Nothing stored: the default (true) is what applies.
  const toggle = await findField("Resume agents after the usage limit resets");
  await waitFor(() => expect(toggle).toBeChecked());
  await userEvent.click(toggle);
  await waitFor(() => expect(sent).toEqual({ agent_auto_resume: false }));
});

// A stateful settings endpoint, so a save is followed by the refetch showing
// the stored value as the real server would.
function statefulSettings() {
  let current: Schemas["Settings"] = {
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
    ...autoStartFixture,
    ...noAgentDefaults,
  };
  server.use(
    http.get("*/api/v1/settings", () => HttpResponse.json(current)),
    http.patch("*/api/v1/settings", async ({ request }) => {
      current = { ...current, ...((await request.json()) as Partial<Schemas["Settings"]>) };
      return HttpResponse.json(current);
    }),
  );
}

test("aChangedFieldSaysUnsavedChangesUntilSavedThenSaved", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  const input = await findField("Claude Code refine model");
  expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  await user.type(input, "opus");
  expect(screen.getAllByText("Unsaved changes")).toHaveLength(1);

  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Saved")).toBeInTheDocument();
  expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
});

test("savedDisappearsAfterAWhileAndOnTheNextEdit", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "opus");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Saved")).toBeInTheDocument();

  await user.type(screen.getByLabelText("Claude Code refine model"), "x");
  expect(screen.queryByText("Saved")).not.toBeInTheDocument();
  expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
});

test("savedGoesAwayOnItsOwn", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Pull request watch"), "0");
  await user.click(screen.getByRole("button", { name: "Save watch time" }));
  expect(await screen.findByText("Saved")).toBeInTheDocument();
  await waitFor(() => expect(screen.queryByText("Saved")).not.toBeInTheDocument(), {
    timeout: 4000,
  });
});

test("revertingAnEditClearsUnsavedChanges", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  const input = await findField("Refine auto start delay");
  await user.type(input, "10m");
  expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
  await user.clear(input);
  expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
});

test("aFailedSaveKeepsUnsavedChangesAndNeverSaysSaved", async () => {
  const user = userEvent.setup();
  statefulSettings();
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "no" },
        { status: 422 },
      ),
    ),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "x");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("no")).toBeInTheDocument();
  expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
  expect(screen.queryByText("Saved")).not.toBeInTheDocument();
});

test("everySaveFormReportsUnsavedChangesAndSaved", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  await findField("Claude Code refine model");
  const edits: Array<[() => Promise<void>, string]> = [
    [
      () => user.type(screen.getByLabelText("Claude Code refine check model"), "haiku"),
      "Save refine check model",
    ],
    [
      () => user.type(screen.getByLabelText("Refine auto start limit"), "3"),
      "Save refine auto start limit",
    ],
    [
      () => selectOption(user, screen.getByLabelText("Claude Code effort"), "low"),
      "Save agent defaults",
    ],
    [() => selectOption(user, screen.getByLabelText("Backend"), "codex"), "Save auto start"],
  ];
  for (const [edit, save] of edits) {
    await edit();
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: save }));
    expect(await screen.findByText("Saved")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument());
  }
});

test("savedShowsWhenTheServerStoresATrimmedValue", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Refine auto start delay"), "10m ");
  await user.click(screen.getByRole("button", { name: "Save refine auto start delay" }));
  expect(await screen.findByText("Saved")).toBeInTheDocument();
});

test("editingAfterASaveAndRevertingDoesNotShowSavedAgain", async () => {
  const user = userEvent.setup();
  statefulSettings();
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "opus");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Saved")).toBeInTheDocument();

  await user.type(screen.getByLabelText("Claude Code refine model"), "x");
  await user.type(screen.getByLabelText("Claude Code refine model"), "{Backspace}");
  expect(screen.queryByText("Saved")).not.toBeInTheDocument();
  expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
});

test("theBackendAndCodexDefaultsAreSavedApartFromClaudes", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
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
        agent_backend: "codex",
        agent_codex_model: "gpt-5.5",
        agent_codex_mode: "read-only",
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<ServerSection />);

  const backend = await findField("Agent backend");
  expect(screen.getByLabelText("Codex mode")).toHaveTextContent("workspace-write (default)");
  await selectOption(user, backend, "Codex");
  await selectOption(user, screen.getByLabelText("Codex model"), "gpt-5.5");
  await selectOption(user, screen.getByLabelText("Codex mode"), "read-only");
  await user.click(screen.getByRole("button", { name: "Save agent defaults" }));

  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toMatchObject({
    agent_backend: "codex",
    agent_codex_model: "gpt-5.5",
    agent_codex_effort: "",
    agent_codex_mode: "read-only",
    agent_model: "",
  });
  await waitFor(() =>
    expect(screen.getByLabelText("Codex mode")).toHaveAttribute("data-value", "read-only"),
  );
});

test("changingTheMergeMethodSavesItAtOnce", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ merge_method: "squash" });
    }),
  );
  renderWithProviders(<ServerSection />);

  const select = await findField("Merge method");
  expect(select).toHaveAttribute("data-value", "");
  await selectOption(user, select, "squash");

  await waitFor(() => expect(bodies).toEqual([{ merge_method: "squash" }]));
});

test("savingTheAutoFallbackBackendSendsAOneItemList", async () => {
  const user = userEvent.setup();
  settings(null, null);
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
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
        refine_auto_fallbacks: ["codex"],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
        ...autoStartFixture,
        ...noAgentDefaults,
      } satisfies Schemas["Settings"]);
    }),
  );
  renderWithProviders(<ServerSection />);

  const select = await findField("Refine auto fallback Backend");
  await selectOption(user, select, "codex");
  await user.click(screen.getByRole("button", { name: "Save refine auto fallback Backend" }));

  await waitFor(() => expect(bodies).toEqual([{ refine_auto_fallbacks: ["codex"] }]));
  await waitFor(() => expect(select).toHaveAttribute("data-value", "codex"));
});

test("savingOfflineShowsYouAreOfflineAndSendsNothing", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({});
    }),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "opus");
  markNetworkError();
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(await screen.findByText("You are offline")).toBeInTheDocument();
  expect(bodies).toEqual([]);
});

test.each([
  ["Claude Code refine model", "Save", "x"],
  ["Claude Code refine check model", "Save refine check model", "x"],
  ["Codex refine model", "Save codex refine model", "x"],
  ["Refine auto start delay", "Save refine auto start delay", "x"],
  ["Refine auto start limit", "Save refine auto start limit", "3"],
  ["Pull request watch", "Save watch time", "1"],
])("editing %s clears the previous error", async (label, button, typed) => {
  const user = userEvent.setup();
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "Not accepted." },
        { status: 422 },
      ),
    ),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField(label), typed);
  await user.click(screen.getByRole("button", { name: button }));
  expect(await screen.findByText("Not accepted.")).toBeInTheDocument();

  await user.type(screen.getByLabelText(label), "9");
  expect(screen.queryByText("Not accepted.")).not.toBeInTheDocument();
});

test("editingAnAgentDefaultClearsThePreviousError", async () => {
  const user = userEvent.setup();
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "Not accepted." },
        { status: 422 },
      ),
    ),
  );
  renderWithProviders(<ServerSection />);

  await selectOption(user, await findField("Agent backend"), "codex");
  await user.click(screen.getByRole("button", { name: "Save agent defaults" }));
  expect(await screen.findByText("Not accepted.")).toBeInTheDocument();

  await selectOption(user, screen.getByLabelText("Agent backend"), "claude");
  expect(screen.queryByText("Not accepted.")).not.toBeInTheDocument();
});

test("fieldsStayDisabledUntilTheSettingsArrive", async () => {
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  server.use(
    http.get("*/api/v1/settings", async () => {
      await gate;
      return HttpResponse.json({
        refine_model: "opus",
        refine_model_default: null,
        launch_template_default: "Work on {id}.",
      });
    }),
  );
  renderWithProviders(<ServerSection />);

  const field = await screen.findByLabelText("Claude Code refine model");
  for (const label of [
    "Claude Code refine model",
    "Claude Code refine check model",
    "Codex refine model",
    "Refine auto start delay",
    "Refine auto start limit",
    "Refine auto fallback Backend",
    "Agent backend",
    "Pull request watch",
    "Merge method",
  ]) {
    expect(screen.getByLabelText(label)).toBeDisabled();
  }
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

  release();
  await waitFor(() => expect(field).toBeEnabled());
  expect(field).toHaveValue("opus");
});

test("savingTheStoredValueWithSpacesTrimsTheField", async () => {
  const user = userEvent.setup();
  settings("opus", null);
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({
        refine_model: "opus",
        refine_model_default: null,
        launch_template_default: "Work on {id}.",
      }),
    ),
  );
  renderWithProviders(<ServerSection />);

  const field = await findField("Claude Code refine model");
  await waitFor(() => expect(field).toHaveValue("opus"));
  await user.type(field, " ");
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() =>
    expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("opus"),
  );
});

test("aRefineUnavailableAnswerOnSaveShowsTheMessageAndLeavesTheFieldEnabled", async () => {
  const user = userEvent.setup();
  const detail = "refine is not available: claude not found";
  server.use(
    http.patch("*/api/v1/settings", () =>
      HttpResponse.json({ title: "Service Unavailable", status: 503, detail }, { status: 503 }),
    ),
  );
  renderWithProviders(<ServerSection />);

  await user.type(await findField("Claude Code refine model"), "opus");
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(await screen.findByText(detail)).toBeInTheDocument();
  expect(screen.getByLabelText("Claude Code refine model")).toBeEnabled();
  expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("opus");
});

test("launchTemplateSavesAndResetsToTheBuiltInText", async () => {
  const user = userEvent.setup();
  const patches: unknown[] = [];
  let stored: string | null = null;
  server.use(
    http.get("*/api/v1/settings", () =>
      HttpResponse.json(settingsBody(null, null, { launch_template: stored })),
    ),
    http.patch("*/api/v1/settings", async ({ request }) => {
      const body = (await request.json()) as { launch_template: string };
      patches.push(body);
      stored = body.launch_template || null;
      return HttpResponse.json(settingsBody(null, null, { launch_template: stored }));
    }),
  );
  renderWithProviders(<ServerSection />);

  const field = await findField("Launch template");
  expect(field).toHaveAttribute("placeholder", "Work on {id}. Reply in {language}.");
  await waitFor(() =>
    expect(screen.getByTestId("server-launch-preview")).toHaveTextContent(
      "Work on MOD-42. Reply in Japanese.",
    ),
  );
  expect(screen.getByRole("button", { name: "Reset to default" })).toBeDisabled();

  await user.type(field, "Do {{id}");
  await waitFor(() => expect(patches).toContainEqual({ launch_template: "Do {id}" }), {
    timeout: 3000,
  });
  const reset = screen.getByRole("button", { name: "Reset to default" });
  await waitFor(() => expect(reset).toBeEnabled());
  await user.click(reset);
  await waitFor(() => expect(patches).toContainEqual({ launch_template: "" }));
  await waitFor(() => expect(field).toHaveValue(""));
});

test("lightweight model can be disabled by clearing its default", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.patch("*/api/v1/settings", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({});
    }),
  );
  renderWithProviders(<ServerSection />);
  const field = await findField("Claude Code refine lightweight model");
  expect(field).toHaveValue("haiku");
  await user.clear(field);
  await user.click(
    screen.getByRole("button", { name: "Save claude code refine lightweight model" }),
  );
  await waitFor(() => expect(bodies).toEqual([{ refine_light_model: "" }]));
});

test.each([
  { runner_list: true, disabled: 3 },
  // Without a list the fields work as long as the server has any CLI.
  { runner_list: false, disabled: 0 },
])("claudeModelFieldsWithOnlyCodex runner_list=$runner_list", async ({ runner_list, disabled }) => {
  const reason = "No runner of the default list has claude.";
  server.use(
    http.get("*/api/v1/refine/status", () =>
      HttpResponse.json({
        available: true,
        runner_list,
        default_language: "Japanese",
        default_backend: "claude",
        backends: [
          { name: "claude", available: false, reason },
          { name: "codex", available: true },
        ],
        model: null,
        running: [],
      } satisfies Schemas["RefineStatus"]),
    ),
  );
  const { queryClient } = renderWithProviders(<ServerSection />);

  await waitFor(() => expect(screen.getByLabelText("Codex refine model")).toBeEnabled());
  await waitFor(() => expect(queryClient.getQueryData(["refine-status"])).toBeDefined());
  await waitFor(() => expect(screen.queryAllByText(reason)).toHaveLength(disabled));
  for (const label of ["model", "check model", "lightweight model"]) {
    const field = screen.getByLabelText(`Claude Code refine ${label}`);
    if (runner_list) expect(field).toBeDisabled();
    else expect(field).toBeEnabled();
  }
  for (const label of ["model", "check model", "lightweight model"]) {
    expect(screen.getByLabelText(`Codex refine ${label}`)).toBeEnabled();
  }
});
