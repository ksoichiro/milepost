import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { AgentSession } from "../../api/types";
import { readDraft } from "../../lib/drafts";
import { getPreferences } from "../../lib/preferences";
import { projects } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { ChatForm } from "./ChatForm";
import { selectOption } from "../../test/select";
import { installSpeech } from "../../test/speech";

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
  await selectOption(user, screen.getByLabelText("Model"), "opus");
  await selectOption(user, screen.getByLabelText("Effort"), "high");
  await user.type(box, "Q");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(bodies).toEqual([{ prompt: "Q", model: "opus", effort: "high" }]));
  // The task start dialog keeps its own choices.
  expect(getPreferences().agentModel).toBeNull();
  first.unmount();

  renderForm();
  await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "opus"));
  expect(screen.getByLabelText("Effort")).toHaveAttribute("data-value", "high");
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

test("projectWithoutRepositorySaysSoAndKeepsTheFormEnabled", async () => {
  server.use(http.get("*/api/v1/projects", () => HttpResponse.json(projects)));
  renderForm();
  expect(
    await screen.findByText(
      "This project has no repository. The agent reads and writes its tasks only.",
    ),
  ).toBeInTheDocument();
  expect(screen.queryByText(/Set the repository path in Settings/)).not.toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
  await waitFor(() => expect(screen.getByPlaceholderText("Ask about this project")).toBeEnabled());
});

test("aTaskOfAProjectWithoutRepositoryOffersToLaunchAProject", async () => {
  server.use(http.get("*/api/v1/projects", () => HttpResponse.json(projects)));
  renderWithProviders(<ChatForm prefix="MOD" task={{ id: "MOD-1", title: "An idea" }} />, {
    route: "/",
  });
  expect(
    await screen.findByText(/Ask the agent to turn this task into a new project/),
  ).toBeInTheDocument();
});

test("aTaskOfAProjectWithRepositoryDoesNotOfferToLaunchAProject", async () => {
  withRepository();
  renderWithProviders(<ChatForm prefix="MOD" task={{ id: "MOD-1", title: "Fix it" }} />, {
    route: "/",
  });
  await waitFor(() => expect(screen.getByRole("textbox", { name: "Question" })).toBeEnabled());
  expect(screen.queryByText(/turn this task into a new project/)).not.toBeInTheDocument();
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
  expect(
    screen.getByText(/Deleting a task, comment or milestone asks for approval/),
  ).toBeInTheDocument();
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
  expect(screen.getByLabelText("Backend")).toHaveAttribute("data-value", "claude");
  await selectOption(user, screen.getByLabelText("Backend"), "codex");
  await user.click(screen.getByLabelText("Model"));
  expect(screen.queryByRole("option", { name: "opus" })).toBeNull();
  expect(screen.getByRole("option", { name: "gpt-5.5" })).toBeInTheDocument();
  await user.keyboard("{Escape}");
  await selectOption(user, screen.getByLabelText("Model"), "gpt-5.5");
  await selectOption(user, screen.getByLabelText("Effort"), "ultra");
  await user.type(box, "Q");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() =>
    expect(bodies).toEqual([{ prompt: "Q", backend: "codex", model: "gpt-5.5", effort: "ultra" }]),
  );
  first.unmount();

  renderForm();
  await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() =>
    expect(screen.getByLabelText("Backend")).toHaveAttribute("data-value", "codex"),
  );
  expect(screen.getByLabelText("Model")).toHaveAttribute("data-value", "gpt-5.5");
  expect(screen.getByLabelText("Effort")).toHaveAttribute("data-value", "ultra");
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

// Images

// jsdom cannot decode images, so the real scaling is covered in
// downscaleImage.test.ts. Here only the type check matters.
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

function png(name = "a.png") {
  return new File([new Uint8Array([137, 80, 78, 71])], name, { type: "image/png" });
}

function captureUploads(release?: Promise<void>) {
  const uploaded: number[] = [];
  let n = 0;
  server.use(
    http.post("*/api/v1/projects/MOD/chat-images", async ({ request }) => {
      uploaded.push((await request.arrayBuffer()).byteLength);
      await release;
      n += 1;
      return HttpResponse.json({ id: `img${n}`, media_type: "image/png", size: 4 });
    }),
  );
  return uploaded;
}

function fileInput() {
  return document.querySelector<HTMLInputElement>('input[type="file"]')!;
}

beforeEach(() => {
  // jsdom has no object URLs.
  URL.createObjectURL = vi.fn(() => "blob:fuda-test");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
});

test("attachedImagesGoWithTheQuestion", async () => {
  const user = userEvent.setup();
  const uploaded = captureUploads();
  const bodies = capture();
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "What is this?");
  await user.upload(fileInput(), png("picked.png"));
  expect(await screen.findByRole("img", { name: "picked.png" })).toBeInTheDocument();
  await waitFor(() => expect(screen.queryByText("Uploading…")).not.toBeInTheDocument());
  expect(uploaded).toEqual([4]);
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(bodies).toEqual([{ prompt: "What is this?", image_ids: ["img1"] }]));
});

test("pasteAndDropAttachToo", async () => {
  const uploaded = captureUploads();
  const { container } = renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  fireEvent.paste(box, { clipboardData: { files: [png("pasted.png")], getData: () => "" } });
  expect(await screen.findByRole("img", { name: "pasted.png" })).toBeInTheDocument();
  fireEvent.drop(container.querySelector("form")!, {
    dataTransfer: { files: [png("dropped.png")], types: ["Files"] },
  });
  expect(await screen.findByRole("img", { name: "dropped.png" })).toBeInTheDocument();
  await waitFor(() => expect(uploaded).toEqual([4, 4]));
});

test("sendWaitsForTheUpload", async () => {
  const user = userEvent.setup();
  let finish: () => void = () => {};
  captureUploads(new Promise<void>((resolve) => (finish = resolve)));
  const bodies = capture();
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "Look");
  await user.upload(fileInput(), png());
  expect(await screen.findByText("Uploading…")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  await user.keyboard("{Meta>}{Enter}{/Meta}");
  expect(bodies).toEqual([]);
  finish();
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
});

test("anImageAloneDoesNotStartAChat", async () => {
  const user = userEvent.setup();
  captureUploads();
  renderForm();
  await waitFor(() => expect(screen.getByPlaceholderText("Ask about this project")).toBeEnabled());
  await user.upload(fileInput(), png());
  await waitFor(() => expect(screen.queryByText("Uploading…")).not.toBeInTheDocument());
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
});

test("helpFormStartsAHelpChatWithoutAProject", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/help-chats", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(created);
    }),
  );
  const { router } = withRouter(renderWithProviders(<ChatForm />, { route: "/help" }));
  expect(await screen.findByRole("heading", { name: "Ask about milepost" })).toBeInTheDocument();
  // No repository to ask about, so nothing blocks the form, and no images.
  expect(screen.queryByText(/repository path/)).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /attach/i })).not.toBeInTheDocument();
  const box = screen.getByLabelText("Question");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "How do I set the port?");
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(bodies).toEqual([{ prompt: "How do I set the port?" }]));
  await waitFor(() => expect(router.state.location.pathname).toBe("/help/c9"));
});

test("suggestIdeasStartsAChatFromTheChosenDirection", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  renderForm();
  await waitFor(() => expect(screen.getByPlaceholderText("Ask about this project")).toBeEnabled());
  await user.click(screen.getByRole("button", { name: "Suggest ideas" }));
  const group = screen.getByRole("group", { name: "Direction" });
  await user.click(within(group).getByRole("button", { name: "Usability" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect((bodies[0] as { prompt: string }).prompt).toMatch(/^Suggest ideas: Usability\n/);
});

test("suggestIdeasUsesTheChosenModelAndLeavesTheDraftAlone", async () => {
  const user = userEvent.setup();
  const bodies = capture();
  renderForm();
  const box = await screen.findByPlaceholderText("Ask about this project");
  await waitFor(() => expect(box).toBeEnabled());
  await user.type(box, "half typed");
  await user.click(screen.getByText("Options"));
  await selectOption(user, screen.getByLabelText("Model"), "opus");
  await user.click(screen.getByRole("button", { name: "Suggest ideas" }));
  await user.click(screen.getByRole("button", { name: "Docs" }));
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toMatchObject({ model: "opus" });
  expect(readDraft("chat", "MOD")).toBe("half typed");
});

test("suggestIdeasPickerStartsOpenWhenAsked", async () => {
  withRouter(
    renderWithProviders(<ChatForm prefix="MOD" suggest />, { route: "/p/MOD/ask?new=true" }),
  );
  expect(await screen.findByRole("group", { name: "Direction" })).toBeInTheDocument();
});

test("suggestIdeasIsNotOfferedForHelpOrTaskChats", async () => {
  withRouter(renderWithProviders(<ChatForm />, { route: "/help" }));
  await screen.findByPlaceholderText("Ask about milepost, for example how to set the port");
  expect(screen.queryByRole("button", { name: "Suggest ideas" })).not.toBeInTheDocument();
});

test("suggestIdeasIsNotOfferedForATaskQuestion", async () => {
  withRouter(
    renderWithProviders(<ChatForm prefix="MOD" task={{ id: "MOD-1", title: "T" }} />, {
      route: "/p/MOD/ask",
    }),
  );
  await screen.findByPlaceholderText("Ask about this project");
  expect(screen.queryByRole("button", { name: "Suggest ideas" })).not.toBeInTheDocument();
});

test("dictation is absent without speech recognition", async () => {
  renderForm();
  await screen.findByRole("textbox", { name: "Question" });
  expect(screen.queryByRole("button", { name: "Dictate" })).toBeNull();
});

test("dictation fills the question after what was typed", async () => {
  const Fake = installSpeech();
  const bodies = capture();
  renderForm();
  const box = await screen.findByRole("textbox", { name: "Question" });
  await userEvent.type(box, "Why");
  const mic = screen.getByRole("button", { name: "Dictate" });
  await userEvent.click(mic);
  expect(mic).toHaveAttribute("aria-pressed", "true");
  Fake.instances[0]!.say("is", " it");
  expect(box).toHaveValue("Why is it");
  await userEvent.click(mic);
  expect(mic).toHaveAttribute("aria-pressed", "false");
  expect(bodies).toEqual([]);
});

test("a denied microphone shows an error", async () => {
  const Fake = installSpeech();
  renderForm();
  await userEvent.click(await screen.findByRole("button", { name: "Dictate" }));
  Fake.instances[0]!.fail("not-allowed");
  expect(await screen.findByRole("alert")).toHaveTextContent("Microphone access was denied.");
});

test("the dictation button is disabled while the question is being sent", async () => {
  installSpeech();
  capture(() => new Promise<Response>(() => {}));
  renderForm();
  const box = await screen.findByRole("textbox", { name: "Question" });
  await userEvent.type(box, "Why");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Dictate" })).toBeDisabled());
});
