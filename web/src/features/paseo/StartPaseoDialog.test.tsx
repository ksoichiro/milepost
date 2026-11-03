import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";
import { StartPaseoDialog } from "./StartPaseoDialog";
import styles from "./StartPaseoDialog.module.css";

type Schemas = components["schemas"];

const providers: Schemas["Provider"][] = [
  {
    id: "claude",
    label: "Claude",
    default_mode: "auto",
    modes: [
      { id: "plan", label: "Plan Mode" },
      { id: "auto", label: "Auto mode" },
    ],
    models: [
      {
        id: "opus",
        label: "Opus",
        thinking: ["low", "medium", "high"],
        default_thinking: "medium",
      },
      { id: "haiku", label: "Haiku", thinking: null, default_thinking: "" },
    ],
  },
  {
    id: "codex",
    label: "Codex",
    default_mode: "auto",
    modes: [],
    models: [{ id: "gpt", label: "GPT", thinking: ["low", "high"], default_thinking: "low" }],
  },
];

const base = tasks[0] as Schemas["Task"];
const detail: Schemas["TaskDetail"] = {
  ...base,
  parent: { ...base, id: "", display_id: "" },
  children: [],
  related: [],
  comments: [],
  activity: [],
  refinements: [],
  pull_requests: [],
  agent_sessions: [],
  images: [],
};

function renderDialog(onClose = vi.fn()) {
  renderWithProviders(
    <StartPaseoDialog task={{ ...detail, prefix: "MOD" }} repoPath="/repo/mod" onClose={onClose} />,
  );
  return onClose;
}

function useProviders() {
  server.use(http.get("*/api/v1/paseo/providers", () => HttpResponse.json(providers)));
}

function problem(status: number, detailText: string, extra: object = {}) {
  return HttpResponse.json(
    { title: "Error", status, detail: detailText, ...extra },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );
}

test("prefillsPromptFromTemplate", async () => {
  setPreferences({ launchTemplate: "{id} をやって" });
  useProviders();
  renderDialog();
  expect(await screen.findByLabelText("Prompt")).toHaveValue("MOD-1 をやって");
  expect(screen.getByText("Start MOD-1 in Paseo")).toBeInTheDocument();
  expect(screen.getByText(/\/repo\/mod/)).toBeInTheDocument();
});

test("changingProviderResetsModelAndThinking", async () => {
  const user = userEvent.setup();
  useProviders();
  renderDialog();
  const provider = await screen.findByLabelText("Provider");
  await waitFor(() => expect(screen.getByLabelText("Model")).toHaveValue("opus"));
  await user.selectOptions(screen.getByLabelText("Thinking"), "high");
  await user.selectOptions(provider, "codex");
  expect(screen.getByLabelText("Model")).toHaveValue("gpt");
  expect(screen.getByLabelText("Thinking")).toHaveValue("low");
});

test("hidesThinkingWhenModelHasNone", async () => {
  const user = userEvent.setup();
  useProviders();
  renderDialog();
  await screen.findByLabelText("Thinking");
  await user.selectOptions(screen.getByLabelText("Model"), "haiku");
  expect(screen.queryByLabelText("Thinking")).not.toBeInTheDocument();
});

test("modeSelectShowsDefaultAndHidesWhenProviderHasNoModes", async () => {
  const user = userEvent.setup();
  useProviders();
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Mode")).toHaveValue("auto"));
  expect(screen.getByRole("option", { name: "Plan Mode" })).toBeInTheDocument();
  await user.selectOptions(screen.getByLabelText("Provider"), "codex");
  expect(screen.queryByLabelText("Mode")).not.toBeInTheDocument();
});

test("changingProviderResetsMode", async () => {
  const user = userEvent.setup();
  useProviders();
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Mode")).toHaveValue("auto"));
  await user.selectOptions(screen.getByLabelText("Mode"), "plan");
  await user.selectOptions(screen.getByLabelText("Provider"), "codex");
  await user.selectOptions(screen.getByLabelText("Provider"), "claude");
  expect(screen.getByLabelText("Mode")).toHaveValue("auto");
});

test("startAlwaysSendsTheShownModeAndRemembersIt", async () => {
  const user = userEvent.setup();
  useProviders();
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ agent_id: "abc", task: detail });
    }),
  );
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Mode")).toHaveValue("auto"));
  await user.click(screen.getByRole("button", { name: "Start" }));
  await screen.findByText("abc");
  expect(bodies[0]).toMatchObject({ mode: "auto" });
  expect(getPreferences().paseoMode).toBe("auto");
});

test("startSendsNonDefaultModeAndSavedModeIsPreselected", async () => {
  const user = userEvent.setup();
  useProviders();
  let body: unknown;
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", async ({ request }) => {
      body = await request.json();
      return HttpResponse.json({ agent_id: "abc", task: detail });
    }),
  );
  setPreferences({ paseoProvider: "claude", paseoMode: "plan" });
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Mode")).toHaveValue("plan"));
  await user.click(screen.getByRole("button", { name: "Start" }));
  await screen.findByText("abc");
  expect(body).toMatchObject({ provider: "claude", mode: "plan" });
  expect(getPreferences().paseoMode).toBe("plan");
});

test("cmdEnterStartsWithEditedPrompt", async () => {
  const user = userEvent.setup();
  useProviders();
  let body: unknown;
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", async ({ request }) => {
      body = await request.json();
      return HttpResponse.json({ agent_id: "abc", task: detail });
    }),
  );
  renderDialog();
  await waitFor(() => expect(screen.getByLabelText("Model")).toHaveValue("opus"));
  await user.selectOptions(screen.getByLabelText("Provider"), "codex");
  const prompt = screen.getByLabelText("Prompt");
  await user.clear(prompt);
  await user.type(prompt, "do it");
  await user.keyboard("{Meta>}{Enter}{/Meta}");
  expect(await screen.findByText("abc")).toBeInTheDocument();
  expect(body).toEqual({
    prompt: "do it",
    provider: "codex",
    model: "gpt",
    thinking: "low",
    mode: "auto",
  });
  expect(getPreferences()).toMatchObject({
    paseoProvider: "codex",
    paseoModel: "gpt",
    paseoThinking: "low",
  });
});

test("successShowsAgentAndOpenButton", async () => {
  const user = userEvent.setup();
  useProviders();
  let opened = "";
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", () =>
      HttpResponse.json({ agent_id: "abc", task: detail }),
    ),
    http.post("*/api/v1/paseo/agents/:id/open", ({ params }) => {
      opened = String(params.id);
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const onClose = renderDialog();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(await screen.findByText("abc")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Start" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Open in Paseo Desktop" }));
  await waitFor(() => expect(opened).toBe("abc"));
  await user.click(screen.getByRole("button", { name: "Close" }));
  expect(onClose).toHaveBeenCalled();
});

test("phoneHidesOpenButton", async () => {
  const user = userEvent.setup();
  mockViewport(375);
  useProviders();
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", () =>
      HttpResponse.json({ agent_id: "abc", task: detail }),
    ),
  );
  renderDialog();
  const dialog = await screen.findByRole("dialog");
  expect(dialog).toHaveClass(styles.sheet ?? "sheet");
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(await screen.findByText("abc")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Open in Paseo Desktop" })).not.toBeInTheDocument();
});

test("failureKeepsDialogAndShowsDetail", async () => {
  const user = userEvent.setup();
  useProviders();
  server.use(http.post("*/api/v1/tasks/MOD-1/paseo-start", () => problem(502, "paseo exploded")));
  renderDialog();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(await screen.findByText("paseo exploded")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Start" })).toBeEnabled();
  expect(screen.getByLabelText("Prompt")).toBeEnabled();
});

test("startedButNotRecordedShowsAgent", async () => {
  const user = userEvent.setup();
  useProviders();
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", () =>
      problem(500, "db down", { agent_id: "abc" }),
    ),
  );
  renderDialog();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(
    await screen.findByText("Agent abc started, but the task was not updated"),
  ).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Start" })).not.toBeInTheDocument();
});

test("networkErrorAsksToCheckPaseo", async () => {
  const user = userEvent.setup();
  useProviders();
  server.use(http.post("*/api/v1/tasks/MOD-1/paseo-start", () => HttpResponse.error()));
  renderDialog();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(
    await screen.findByText("The agent may have started. Check Paseo before trying again."),
  ).toBeInTheDocument();
});

test("providersErrorShowsReason", async () => {
  server.use(http.get("*/api/v1/paseo/providers", () => problem(503, "paseo is not installed")));
  renderDialog();
  expect(await screen.findByText("paseo is not installed")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Start" })).toBeDisabled();
});

test("closeIsIgnoredWhilePendingAndOutcomeShows", async () => {
  const user = userEvent.setup();
  useProviders();
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let requests = 0;
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", async () => {
      requests += 1;
      await gate;
      return HttpResponse.json({ agent_id: "abc", task: detail });
    }),
  );
  const onClose = renderDialog();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(requests).toBe(1));
  await user.keyboard("{Escape}");
  await user.keyboard("{Meta>}{Enter}{/Meta}");
  expect(onClose).not.toHaveBeenCalled();
  release();
  expect(await screen.findByText("abc")).toBeInTheDocument();
  expect(requests).toBe(1);
});

test("emptyProviderListShowsMessageAndKeepsStartDisabled", async () => {
  server.use(http.get("*/api/v1/paseo/providers", () => HttpResponse.json([])));
  renderDialog();
  expect(await screen.findByText("No Paseo providers are available")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Start" })).toBeDisabled();
});

test("warnsAboutOpenQuestionsWithoutBlocking", async () => {
  useProviders();
  renderWithProviders(
    <StartPaseoDialog
      task={{ ...detail, body: "**[TBD: version]**\n\n**[TBD: biome]**", prefix: "MOD" }}
      repoPath="/repo/mod"
      onClose={vi.fn()}
    />,
  );

  expect(screen.getByText("2 open questions remain in the description.")).toBeInTheDocument();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
});

test("noWarningWithoutOpenQuestions", async () => {
  useProviders();
  renderDialog();
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  expect(screen.queryByText(/open question/)).toBeNull();
});
