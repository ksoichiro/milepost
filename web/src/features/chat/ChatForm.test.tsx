import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test } from "vitest";
import type { AgentSession } from "../../api/types";
import { readDraft } from "../../lib/drafts";
import { getPreferences } from "../../lib/preferences";
import { projects } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { ChatForm } from "./ChatForm";

const created = { id: "c9", kind: "chat", state: "idle", title: "Why" } as AgentSession;

function withRepository() {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(projects.map((project) => ({ ...project, repo_path: "/repo" }))),
    ),
  );
}

function capture(respond: () => Response | Promise<Response> = () => HttpResponse.json(created)) {
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/projects/MOD/chats", async ({ request }) => {
      bodies.push(await request.json());
      return respond();
    }),
  );
  return bodies;
}

// renderWithProviders types its result as a union; with a route it always
// carries the router.
function withRouter<T extends object>(view: T): Extract<T, { router: unknown }> {
  if (!("router" in view)) throw new Error("rendered without a router");
  return view as Extract<T, { router: unknown }>;
}

function renderForm() {
  return withRouter(renderWithProviders(<ChatForm prefix="MOD" />, { route: "/p/MOD/ask" }));
}

beforeEach(() => {
  withRepository();
});

test("showsThePlaceholder", async () => {
  renderForm();
  expect(await screen.findByPlaceholderText("Ask about this project")).toBeInTheDocument();
});

test("cmdEnterSends", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "How is refine started?");
  await user.keyboard("{Meta>}{Enter}{/Meta}");
  await waitFor(() => expect(bodies).toEqual([{ prompt: "How is refine started?" }]));
});

test("optionsHoldModelAndEffortAndRememberThem", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  const first = renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.click(screen.getByText("Options"));
  await user.selectOptions(screen.getByLabelText("Model"), "opus");
  await user.selectOptions(screen.getByLabelText("Effort"), "high");
  await user.type(box, "Q");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(bodies).toEqual([{ prompt: "Q", model: "opus", effort: "high" }]));
  // The task start dialog keeps its own choices.
  expect(getPreferences().agentModel).toBeNull();
  first.unmount();

  renderForm();
  await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(screen.getByLabelText("Model")).toHaveValue("opus"));
  expect(screen.getByLabelText("Effort")).toHaveValue("high");
});

test("showsStartingThenOpensTheChat", async () => {
  const user = userEvent.setup();
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  capture(async () => {
    await gate;
    return HttpResponse.json(created);
  });
  const { router } = renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "Why?");
  await user.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByText("Starting…")).toBeInTheDocument();
  release();
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask/c9"));
});

test("showsTheReasonOfAFailedStart", async () => {
  const user = userEvent.setup();
  capture(() =>
    HttpResponse.json(
      { status: 502, title: "Bad Gateway", detail: "claude exited: not logged in" },
      { status: 502, headers: { "Content-Type": "application/problem+json" } },
    ),
  );
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "Why?");
  await user.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("claude exited: not logged in");
  expect(box).toHaveValue("Why?");
});

test("projectWithoutRepositoryShowsTheHintAndDisablesTheForm", async () => {
  server.use(http.get("*/api/v1/projects", () => HttpResponse.json(projects)));
  renderForm();
  expect(
    await screen.findByText(/Set the repository path in Settings to ask about the repository/),
  ).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/p/MOD/settings");
  expect(screen.getByPlaceholderText("Ask about this project")).toBeDisabled();
});

test("unavailableAgentSessionsShowTheReason", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: false, reason: "claude not found", finish_available: true }),
    ),
  );
  renderForm();
  expect(await screen.findByText("claude not found")).toBeInTheDocument();
  expect(screen.getByPlaceholderText("Ask about this project")).toBeDisabled();
});

test("aTaskFormShowsThePrefillAndSendsTheTask", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  const started: string[] = [];
  const view = withRouter(
    renderWithProviders(
      <ChatForm
        prefix="MOD"
        task={{ id: "MOD-1", title: "Fix it" }}
        initialPrompt="What blocks this?"
        onStarted={(id) => started.push(id)}
      />,
      { route: "/p/MOD/tasks/MOD-1" },
    ),
  );
  expect(await screen.findByText("Ask about this task")).toBeInTheDocument();
  expect(screen.getByText(/The agent reads the task and the repository/)).toBeInTheDocument();
  expect(screen.getByText(/asks for approval/)).toBeInTheDocument();
  const box = await screen.findByLabelText("Question");
  expect(box).toHaveValue("What blocks this?");
  await waitFor(() => expect(box).toBeEnabled());
  await user.click(box);
  await user.keyboard("{Meta>}{Enter}{/Meta}");
  await waitFor(() => expect(bodies).toEqual([{ prompt: "What blocks this?", task: "MOD-1" }]));
  await waitFor(() => expect(started).toEqual(["c9"]));
  expect(view.router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
});

test("codexHasItsOwnChoicesAndSendsTheBackend", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  const first = renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.click(screen.getByText("Options"));
  expect(screen.getByLabelText("Backend")).toHaveValue("claude");
  await user.selectOptions(screen.getByLabelText("Backend"), "codex");
  expect(screen.queryByRole("option", { name: "opus" })).toBeNull();
  await user.selectOptions(screen.getByLabelText("Model"), "gpt-5.5");
  await user.selectOptions(screen.getByLabelText("Effort"), "ultra");
  await user.type(box, "Q");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() =>
    expect(bodies).toEqual([{ prompt: "Q", backend: "codex", model: "gpt-5.5", effort: "ultra" }]),
  );
  first.unmount();

  renderForm();
  await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(screen.getByLabelText("Backend")).toHaveValue("codex"));
  expect(screen.getByLabelText("Model")).toHaveValue("gpt-5.5");
  expect(screen.getByLabelText("Effort")).toHaveValue("ultra");
});

test("aClaudeQuestionLeavesTheBackendOut", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "Q");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).not.toHaveProperty("backend");
});

test("clearsTheSavedDraftAfterASend", async () => {
  const user = userEvent.setup();
  capture();
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "Why?");
  expect(readDraft("chat", "MOD")).toBe("Why?");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(readDraft("chat", "MOD")).toBe(""));
});

// claude takes up to 30 seconds to come up. Leaving the form meanwhile unmounts
// it, and a per-call mutate callback no longer runs, so the draft used to stay.
test("clearsTheSavedDraftWhenTheFormWasLeftWhileStarting", async () => {
  const user = userEvent.setup();
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const bodies = capture(async () => {
    await gate;
    return HttpResponse.json(created);
  });
  const view = renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "Why?");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  view.unmount();
  release();
  await waitFor(() => expect(readDraft("chat", "MOD")).toBe(""));
});
