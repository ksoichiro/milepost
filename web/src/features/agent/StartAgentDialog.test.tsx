import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { getPreferences, setPreferences } from "../../lib/preferences";
import {
  agentJob,
  autoStartFixture,
  noAgentDefaults,
  tasks,
  workKind,
  workKinds,
} from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { projectRunner, runner, serveProjectRunners, serveRunners } from "../../test/runners";
import { server } from "../../test/server";
import { StartAgentDialog } from "./StartAgentDialog";
import { selectOption } from "../../test/select";

type Schemas = components["schemas"];

const base = tasks[0] as Schemas["Task"];
const PROMPT = "Work on MOD-1. Reply in Japanese.";
const created = { id: "s9", state: "running" } as Schemas["AgentSession"];

function renderDialog(
  onStarted = vi.fn(),
  onClose = vi.fn(),
  launchTemplate?: string,
  refineLanguage?: string,
) {
  renderWithProviders(
    <StartAgentDialog
      task={{ ...base, prefix: "MOD" }}
      repoPath="/repo/mod"
      launchTemplate={launchTemplate}
      refineLanguage={refineLanguage}
      onClose={onClose}
      onStarted={onStarted}
    />,
  );
  return { onStarted, onClose };
}

function capture() {
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/agent-sessions", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(
        { session: created, job: agentJob({ kind: "start", session_id: created.id }) },
        { status: 202 },
      );
    }),
  );
  return bodies;
}

test("questionsForTheWorkAreNotCountedAsOpen", async () => {
  const body = "**[TBD: version]**\n\n**[Ask during work: which layout]**";
  renderWithProviders(
    <StartAgentDialog
      task={{ ...base, prefix: "MOD", body }}
      repoPath="/repo/mod"
      onClose={vi.fn()}
      onStarted={vi.fn()}
    />,
  );
  expect(
    await screen.findByText("1 open question remains in the description."),
  ).toBeInTheDocument();
});

test("promptComesFromTheProjectLaunchTemplate", async () => {
  renderDialog(vi.fn(), vi.fn(), "Work on {id}: {title}");
  await waitFor(() =>
    expect(screen.getByLabelText("Prompt")).toHaveValue("Work on MOD-1: " + base.title),
  );
});

test("promptFallsBackToTheServerTemplateThenTheBuiltInOne", async () => {
  renderDialog(vi.fn(), vi.fn(), "");
  await waitFor(() =>
    expect(screen.getByLabelText("Prompt")).toHaveValue("Work on MOD-1. Reply in Japanese."),
  );
});

test("promptUsesTheServerLaunchTemplateAndTheProjectLanguage", async () => {
  agentSettings({ launch_template: "Do {id} in {language}" });
  renderDialog(vi.fn(), vi.fn(), "", "French");
  await waitFor(() => expect(screen.getByLabelText("Prompt")).toHaveValue("Do MOD-1 in French"));
});

test("promptAddsTheAgentInstructionsOfTheTasksWorkKinds", async () => {
  workKinds.push(
    workKind(1, { name: "review", agent_instructions: "Answer the review comments." }),
    workKind(2, { name: "spike", agent_instructions: "Not used by the project." }),
  );
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json({
        ...base,
        labels: [
          { id: "l1", name: "Review", color: "" },
          { id: "l2", name: "spike", color: "" },
        ],
        related: [],
        branches: [],
        agent_sessions: [],
      }),
    ),
  );
  renderWithProviders(
    <StartAgentDialog
      task={{ ...base, prefix: "MOD" }}
      repoPath="/repo/mod"
      workKinds={["review"]}
      onClose={vi.fn()}
      onStarted={vi.fn()}
    />,
  );
  await waitFor(() =>
    expect(screen.getByLabelText("Prompt")).toHaveValue(PROMPT + "\n\nAnswer the review comments."),
  );
});

test("startSendsChoices", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  const { onStarted } = renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Prompt")).toHaveValue(PROMPT));
  await selectOption(user, screen.getByLabelText("Model"), "opus");
  await selectOption(user, screen.getByLabelText("Effort"), "high");
  await selectOption(user, screen.getByLabelText("Mode"), "plan");
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(onStarted).toHaveBeenCalledWith(created));
  expect(bodies).toEqual([
    { prompt: PROMPT, model: "opus", effort: "high", permission_mode: "plan" },
  ]);
});

test("startLeavesDefaultsOut", async () => {
  const user = userEvent.setup();
  setPreferences({ agentModel: null, agentEffort: null, agentMode: null });
  const bodies = capture();
  renderDialog();
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toMatchObject({ permission_mode: "auto" });
  expect(bodies[0]).not.toHaveProperty("model");
  expect(bodies[0]).not.toHaveProperty("effort");
});

test("startRemembersChoices", async () => {
  const user = userEvent.setup();
  setPreferences({ agentModel: null, agentEffort: null, agentMode: null });
  capture();
  renderDialog();
  await selectOption(user, screen.getByLabelText("Model"), "sonnet");
  await selectOption(user, screen.getByLabelText("Effort"), "low");
  await selectOption(user, screen.getByLabelText("Mode"), "acceptEdits");
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(getPreferences().agentModel).toBe("sonnet"));
  expect(getPreferences()).toMatchObject({ agentEffort: "low", agentMode: "acceptEdits" });
});

test("startShowsTheFailure", async () => {
  const user = userEvent.setup();
  server.use(
    http.post("*/api/v1/tasks/MOD-1/agent-sessions", () =>
      HttpResponse.json(
        { title: "Bad Gateway", status: 502, detail: "claude exited" },
        { status: 502, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  const { onStarted } = renderDialog();
  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("claude exited");
  expect(onStarted).not.toHaveBeenCalled();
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

test("opensWithTheServerDefaults", async () => {
  setPreferences({
    agentModel: null,
    agentEffort: null,
    agentMode: null,
    agentChoiceDefaults: null,
  });
  agentSettings({ agent_model: "opus", agent_effort_default: "high", agent_mode: "plan" });
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "opus"));
  expect(screen.getByLabelText("Effort")).toHaveAttribute("data-value", "high");
  expect(screen.getByLabelText("Mode")).toHaveAttribute("data-value", "plan");
});

test("keepsTheRememberedChoiceUntilTheDefaultChanges", async () => {
  setPreferences({
    agentModel: "haiku",
    agentEffort: null,
    agentMode: "manual",
    agentChoiceDefaults: { model: "opus", effort: "", mode: "auto" },
  });
  agentSettings({ agent_model: "opus", agent_mode: "plan" });
  renderDialog();
  // Mode's default moved from auto to plan after the choice; model's did not.
  await waitFor(() => expect(screen.getByLabelText("Mode")).toHaveAttribute("data-value", "plan"));
  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "haiku");
});

test("startRemembersTheDefaultsItWasMadeAgainst", async () => {
  const user = userEvent.setup();
  setPreferences({
    agentModel: null,
    agentEffort: null,
    agentMode: null,
    agentChoiceDefaults: null,
  });
  agentSettings({ agent_model: "opus" });
  capture();
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "opus"));
  await selectOption(user, screen.getByLabelText("Model"), "sonnet");
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(getPreferences().agentModel).toBe("sonnet"));
  expect(getPreferences().agentChoiceDefaults).toEqual({ model: "opus", effort: "", mode: "auto" });
});

test("aChangeMadeBeforeTheSettingsArriveIsKept", async () => {
  const user = userEvent.setup();
  setPreferences({
    agentModel: null,
    agentEffort: null,
    agentMode: null,
    agentChoiceDefaults: null,
  });
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  server.use(
    http.get("*/api/v1/settings", async () => {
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
      } satisfies Schemas["Settings"]);
    }),
  );
  renderDialog();
  await selectOption(user, screen.getByLabelText("Model"), "haiku");
  release();
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "haiku");
});

test("codexHasItsOwnChoicesAndSendsTheBackend", async () => {
  const user = userEvent.setup();
  setPreferences({ agentModel: "opus", agentBackend: null, agentCodexModel: null });
  const bodies = capture();
  const { onStarted } = renderDialog();
  expect(screen.getByLabelText("Backend")).toHaveAttribute("data-value", "claude");
  await selectOption(user, screen.getByLabelText("Backend"), "codex");
  // Claude's choices are gone, Codex's are offered with its own default mode.
  await user.click(screen.getByLabelText("Model"));
  expect(screen.queryByRole("option", { name: "opus" })).toBeNull();
  expect(screen.getByRole("option", { name: "gpt-5.5" })).toBeInTheDocument();
  await user.keyboard("{Escape}");
  expect(screen.getByLabelText("Mode")).toHaveAttribute("data-value", "workspace-write");
  await selectOption(user, screen.getByLabelText("Model"), "gpt-5.5");
  await selectOption(user, screen.getByLabelText("Effort"), "ultra");
  await selectOption(user, screen.getByLabelText("Mode"), "read-only");
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(onStarted).toHaveBeenCalled());
  expect(bodies).toEqual([
    {
      prompt: expect.any(String),
      backend: "codex",
      model: "gpt-5.5",
      effort: "ultra",
      permission_mode: "read-only",
    },
  ]);
  // Codex's choices are remembered apart from Claude's.
  expect(getPreferences()).toMatchObject({
    agentBackend: "codex",
    agentCodexModel: "gpt-5.5",
    agentCodexEffort: "ultra",
    agentCodexMode: "read-only",
    agentModel: "opus",
  });
});

test("opensWithTheCodexBackendAndItsDefaultsFromTheServer", async () => {
  setPreferences({ agentBackend: null, agentBackendDefault: null, agentCodexChoiceDefaults: null });
  agentSettings({
    agent_backend_default: "codex",
    agent_codex_model: "gpt-5.6-luna",
    agent_codex_mode_default: "auto-review",
  });
  renderDialog();
  await waitFor(() =>
    expect(screen.getByLabelText("Backend")).toHaveAttribute("data-value", "codex"),
  );
  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "gpt-5.6-luna");
  expect(screen.getByLabelText("Mode")).toHaveAttribute("data-value", "auto-review");
});

test("aClaudeStartLeavesTheBackendOut", async () => {
  const user = userEvent.setup();
  setPreferences({ agentBackend: null });
  const bodies = capture();
  renderDialog();
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).not.toHaveProperty("backend");
});

test("startBranchesFromPrerequisite", async () => {
  const user = userEvent.setup();
  const prerequisite = {
    ...base,
    id: "t2",
    display_id: "MOD-2",
    status_category: "in_progress",
    branches: [{ branch: "prereq-work", head_sha: "abc1234", merge: { stage: "branch" } }],
    related: [],
  };
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json({
        ...base,
        related: [{ display_id: "MOD-2", title: "prerequisite", kind: "blocked_by" }],
        branches: [],
        agent_sessions: [],
      }),
    ),
    http.get("*/api/v1/tasks/MOD-2", () => HttpResponse.json(prerequisite)),
  );
  const bodies = capture();
  renderDialog();
  const select = await screen.findByLabelText("Branch from");
  await waitFor(() => expect(select).toHaveAttribute("data-value", "prereq-work"));
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toMatchObject({ base_branch: "prereq-work" });
});

test("prerequisiteInAnotherProjectOffersNoBranch", async () => {
  const prerequisite = {
    ...base,
    id: "t9",
    project_id: "01PROJTOYS",
    prefix: "TOYS",
    display_id: "TOYS-1",
    status_category: "in_progress",
    branches: [{ branch: "toys-work", head_sha: "abc1234", merge: { stage: "branch" } }],
    related: [],
  };
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json({
        ...base,
        related: [{ display_id: "TOYS-1", title: "study", kind: "blocked_by" }],
        branches: [],
        agent_sessions: [],
      }),
    ),
    http.get("*/api/v1/tasks/TOYS-1", () => HttpResponse.json(prerequisite)),
  );
  capture();
  renderDialog();
  await screen.findByLabelText("Prompt");
  // Its branch is in another repository and can be no base.
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByLabelText("Branch from")).toBeNull();
});

test("startWithoutPrerequisitesHasNoBranchSelect", async () => {
  capture();
  renderDialog();
  await screen.findByLabelText("Prompt");
  expect(screen.queryByLabelText("Branch from")).toBeNull();
});

function limitReply(claude: number, codex: number) {
  const reset = new Date(Date.now() + 3 * 3600_000).toISOString();
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) => {
      const used = new URL(request.url).searchParams.get("backend") === "codex" ? codex : claude;
      return HttpResponse.json({
        received_at: new Date().toISOString(),
        five_hour: { utilization: used, resets_at: reset },
        seven_day: null,
      });
    }),
  );
}

test("limitSuggestsTheOtherBackend", async () => {
  const user = userEvent.setup();
  setPreferences({ agentBackend: "claude" });
  limitReply(1, 0.2);
  renderDialog();
  expect(await screen.findByText(/Claude Code has reached its usage limit/)).toHaveTextContent(
    /resets .*Consider Codex instead/,
  );
  // Only a suggestion: the select stays, and it is judged again on change.
  expect(screen.getByLabelText("Backend")).toHaveAttribute("data-value", "claude");
  await selectOption(user, screen.getByLabelText("Backend"), "codex");
  await waitFor(() => expect(screen.queryByRole("status")).not.toBeInTheDocument());
});

test("limitSaysAllBackendsAreFull", async () => {
  setPreferences({ agentBackend: "claude" });
  limitReply(1, 1);
  renderDialog();
  const note = await screen.findByText(/All backends have reached their usage limit/);
  expect(note).toHaveTextContent(/Claude Code resets .*Codex resets /);
});

test("limitSuggestsOnlyABackendTheRunnerHas", async () => {
  const user = userEvent.setup();
  setPreferences({ agentBackend: "claude" });
  serveProjectRunners([projectRunner("studio"), projectRunner("laptop")]);
  serveRunners([
    runner("studio", {
      capabilities: { tools: { claude: { found: true }, codex: { found: false } } },
    }),
    runner("laptop", {
      capabilities: { tools: { claude: { found: true }, codex: { found: true } } },
    }),
  ]);
  limitReply(1, 0.2);
  renderDialog();
  const field = await screen.findByRole("combobox", { name: "Runner" });
  await waitFor(() =>
    expect(screen.getByRole("status")).toHaveTextContent(
      /^Claude Code has reached its usage limit \(Claude Code resets [^)]*\)\.$/,
    ),
  );
  await selectOption(user, field, "laptop");
  expect(await screen.findByText(/Consider Codex instead/)).toBeInTheDocument();
});

test("limitOfABackendTheRunnerLacksIsNotCounted", async () => {
  setPreferences({ agentBackend: "claude" });
  // A tool the runner does not report is missing too.
  serveRunners([runner("local", { capabilities: { tools: { claude: { found: true } } } })]);
  limitReply(1, 1);
  renderDialog();
  await waitFor(() =>
    expect(screen.getByRole("status")).toHaveTextContent(
      /^Claude Code has reached its usage limit \(Claude Code resets [^)]*\)\.$/,
    ),
  );
});

test("limitIsOfTheRunnerTheSessionGoesTo", async () => {
  const user = userEvent.setup();
  setPreferences({ agentBackend: "claude" });
  serveProjectRunners([
    projectRunner("studio"),
    projectRunner("local", { repo_path: "/repo/mod" }),
  ]);
  const reset = new Date(Date.now() + 3 * 3600_000).toISOString();
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) => {
      const query = new URL(request.url).searchParams;
      const full = query.get("runner_id") === "local" && query.get("backend") === "claude";
      return HttpResponse.json({
        received_at: new Date().toISOString(),
        five_hour: { utilization: full ? 1 : 0.1, resets_at: reset },
        seven_day: null,
      });
    }),
  );
  renderDialog();
  const field = await screen.findByRole("combobox", { name: "Runner" });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByText(/has reached its usage limit/)).not.toBeInTheDocument();
  await selectOption(user, field, "local");
  expect(await screen.findByText(/Claude Code has reached its usage limit/)).toBeInTheDocument();
});

test("noLimitNoticeBelowTheLimit", async () => {
  setPreferences({ agentBackend: "claude" });
  limitReply(0.99, 0.5);
  renderDialog();
  await screen.findByLabelText("Prompt");
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByRole("status")).not.toBeInTheDocument();
});

// jsdom cannot decode images; only the type check matters here.
vi.mock("../../lib/downscaleImage", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/downscaleImage")>();
  return {
    ...actual,
    downscaleImage: (file: File) =>
      actual.downscaleImage(file, {
        decode: async () => ({ width: 10, height: 10 }),
        encode: async () => new Blob(),
      }),
  };
});

beforeEach(() => {
  URL.createObjectURL = vi.fn(() => "blob:fuda-test");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
});

test("attachedImagesGoWithThePrompt", async () => {
  const user = userEvent.setup();
  server.use(
    http.post("*/api/v1/projects/MOD/chat-images", () =>
      HttpResponse.json({ id: "img1", media_type: "image/png", size: 4 }),
    ),
  );
  const bodies = capture();
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Prompt")).toHaveValue(PROMPT));
  const file = new File([new Uint8Array([137, 80, 78, 71])], "shot.png", { type: "image/png" });
  await user.upload(document.querySelector<HTMLInputElement>('input[type="file"]')!, file);
  expect(await screen.findByRole("img", { name: "shot.png" })).toBeInTheDocument();
  await waitFor(() => expect(screen.queryByText("Uploading…")).not.toBeInTheDocument());
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toMatchObject({ prompt: PROMPT, image_ids: ["img1"] });
});

test("noRunnerFieldForAProjectOnOneRunner", async () => {
  serveProjectRunners([projectRunner("studio")]);
  renderDialog();
  // The path is the one on the machine the agent runs on.
  expect(await screen.findByText("/on/studio")).toBeInTheDocument();
  expect(screen.queryByRole("combobox", { name: "Runner" })).toBeNull();
});

test("theFirstOnlineRunnerIsShownAndAnotherOneIsSentOnlyWhenChosen", async () => {
  const user = userEvent.setup();
  serveProjectRunners([
    projectRunner("studio", { status: "offline", last_seen_at: "2026-12-01T00:00:00Z" }),
    projectRunner("local", { repo_path: "/repo/mod" }),
  ]);
  const bodies = capture();
  renderDialog();
  const field = await screen.findByRole("combobox", { name: "Runner" });
  expect(field).toHaveTextContent("This server");
  const start = () => screen.getByRole("button", { name: "Start" });
  await waitFor(() => expect(start()).toBeEnabled());
  await user.click(start());
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).not.toHaveProperty("runner");

  await waitFor(() => expect(field).toBeEnabled());
  await selectOption(user, field, "studio");
  expect(screen.getByText("/on/studio")).toBeInTheDocument();
  expect(screen.getByText(/studio: offline since .* waits until studio can take it/)).toBeVisible();
  await user.click(start());
  await waitFor(() => expect(bodies).toHaveLength(2));
  expect(bodies[1]).toMatchObject({ runner: "studio" });
});

test("aFullRunnerWarnsAndStartsOnlyAfterAConfirmation", async () => {
  const user = userEvent.setup();
  serveRunners([runner("local", { max_sessions: 1, working_sessions: 1 })]);
  const bodies = capture();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  renderDialog();
  expect(await screen.findByText(/This server is at its limit: 1 of 1/)).toBeVisible();
  const start = screen.getByRole("button", { name: "Start" });
  await waitFor(() => expect(start).toBeEnabled());
  await user.click(start);
  expect(confirm).toHaveBeenCalledWith(
    "This server is at its limit: 1 of 1 agents are working. Start one more anyway?",
  );
  expect(bodies).toHaveLength(0);
  confirm.mockReturnValue(true);
  await user.click(start);
  await waitFor(() => expect(bodies).toHaveLength(1));
  confirm.mockRestore();
});

test("aRunnerBelowItsLimitStartsWithoutAQuestion", async () => {
  const user = userEvent.setup();
  serveRunners([runner("local", { max_sessions: 2, working_sessions: 1 })]);
  const bodies = capture();
  const confirm = vi.spyOn(window, "confirm");
  renderDialog();
  const start = await screen.findByRole("button", { name: "Start" });
  await waitFor(() => expect(start).toBeEnabled());
  await user.click(start);
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(confirm).not.toHaveBeenCalled();
  confirm.mockRestore();
});
