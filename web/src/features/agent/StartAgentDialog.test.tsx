import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { StartAgentDialog } from "./StartAgentDialog";

type Schemas = components["schemas"];

const base = tasks[0] as Schemas["Task"];
const created = { id: "s9", state: "running" } as Schemas["AgentSession"];

function renderDialog(onStarted = vi.fn(), onClose = vi.fn()) {
  renderWithProviders(
    <StartAgentDialog
      task={{ ...base, prefix: "MOD" }}
      repoPath="/repo/mod"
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
      return HttpResponse.json(created, { status: 201 });
    }),
  );
  return bodies;
}

test("startSendsChoices", async () => {
  const user = userEvent.setup();
  setPreferences({ launchTemplate: "{id} をやって" });
  const bodies = capture();
  const { onStarted } = renderDialog();
  expect(screen.getByLabelText("Prompt")).toHaveValue("MOD-1 をやって");
  await user.selectOptions(screen.getByLabelText("Model"), "opus");
  await user.selectOptions(screen.getByLabelText("Effort"), "high");
  await user.selectOptions(screen.getByLabelText("Mode"), "plan");
  await user.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(onStarted).toHaveBeenCalledWith(created));
  expect(bodies).toEqual([
    { prompt: "MOD-1 をやって", model: "opus", effort: "high", permission_mode: "plan" },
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
  await user.selectOptions(screen.getByLabelText("Model"), "sonnet");
  await user.selectOptions(screen.getByLabelText("Effort"), "low");
  await user.selectOptions(screen.getByLabelText("Mode"), "acceptEdits");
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
