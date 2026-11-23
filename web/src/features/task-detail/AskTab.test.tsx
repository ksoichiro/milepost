import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { AgentChat, AgentSession, TaskDetail } from "../../api/types";
import { projects } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AskTab } from "./AskTab";
import { selectOption } from "../../test/select";

const task = { id: "01TASK", display_id: "MOD-1", title: "Add ore config" } as TaskDetail;

function summary(id: string, title: string, created: string, extra: Partial<AgentChat> = {}) {
  return {
    id,
    title,
    state: "idle",
    badge: "",
    task: "MOD-1",
    created_at: created,
    updated_at: created,
    ...extra,
  } as AgentChat;
}

function session(id: string, title: string): AgentSession {
  return {
    id,
    kind: "chat",
    task_id: "01TASK",
    project_id: "01PROJMOD",
    title,
    state: "idle",
    attention: "",
    worktree_path: "",
    preview_url: null,
    resume_at: null,
    created_at: "2026-11-01T00:00:00Z",
    updated_at: "2026-11-01T00:00:00Z",
  } as unknown as AgentSession;
}

let chats: AgentChat[] = [];
let renames: unknown[] = [];
let deletes: string[] = [];
const sessions: Record<string, AgentSession> = {
  old: session("old", "Older question"),
  new: session("new", "Newest question"),
};

function withRepository(repoPath = "/repo") {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(projects.map((project) => ({ ...project, repo_path: repoPath }))),
    ),
  );
}

beforeEach(() => {
  chats = [];
  renames = [];
  deletes = [];
  withRepository();
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({ five_hour: null, seven_day: null, received_at: null }),
    ),
    http.get("*/api/v1/projects/MOD/chats", ({ request }) => {
      expect(new URL(request.url).searchParams.get("task")).toBe("MOD-1");
      return HttpResponse.json({ items: chats });
    }),
    http.get("*/api/v1/agent-sessions/:sid", ({ params }) => {
      const found = sessions[String(params.sid)];
      return found ? HttpResponse.json(found) : new HttpResponse(null, { status: 404 });
    }),
    http.get("*/api/v1/agent-sessions/:sid/events", () => HttpResponse.json({ events: [] })),
    http.get("*/api/v1/agent-sessions/:sid/stream", () => new Promise<Response>(() => {})),
    http.patch("*/api/v1/agent-sessions/:sid", async ({ request }) => {
      renames.push(await request.json());
      return HttpResponse.json(sessions.new);
    }),
    http.delete("*/api/v1/agent-sessions/:sid", ({ params }) => {
      deletes.push(String(params.sid));
      return new HttpResponse(null, { status: 204 });
    }),
  );
});

afterEach(() => {
  vi.restoreAllMocks();
});

function renderTab(props: { requested?: string; prompt?: string } = {}) {
  return renderWithProviders(<AskTab prefix="MOD" task={task} {...props} />, {
    route: "/p/MOD/tasks/MOD-1?tab=ask",
  });
}

test("withoutChatsShowsTheFormPrefilledWithTheTask", async () => {
  renderTab();
  const box = await screen.findByRole("textbox", { name: "Question" });
  expect((box as HTMLTextAreaElement).value).toContain("MOD-1");
  expect((box as HTMLTextAreaElement).value).toContain("Add ore config");
  expect(screen.getByText(/Ask questions about this task/)).toBeInTheDocument();
});

test("aGivenPromptPrefillsTheForm", async () => {
  renderTab({ prompt: "Is this still needed?" });
  expect(await screen.findByRole("textbox", { name: "Question" })).toHaveValue(
    "Is this still needed?",
  );
});

test("aGivenPromptShowsTheFormEvenWithChats", async () => {
  chats = [summary("new", "Newest question", "2026-11-02T00:00:00Z")];
  renderTab({ prompt: "Is this still needed?" });
  expect(await screen.findByRole("textbox", { name: "Question" })).toHaveValue(
    "Is this still needed?",
  );
  expect(screen.queryByRole("toolbar", { name: "Chat" })).not.toBeInTheDocument();
});

test("theFormOffersBackToTheConversationOnlyWithChats", async () => {
  const user = userEvent.setup();
  chats = [summary("new", "Newest question", "2026-11-02T00:00:00Z")];
  const first = renderTab({ prompt: "Q?" });
  await user.click(await screen.findByRole("button", { name: "Back to chat" }));
  expect(await screen.findByRole("toolbar", { name: "Chat" })).toBeInTheDocument();
  first.unmount();

  chats = [];
  renderTab();
  await screen.findByRole("textbox", { name: "Question" });
  expect(screen.queryByRole("button", { name: "Back to chat" })).not.toBeInTheDocument();
});

test("pickingAChatWritesItToTheUrl", async () => {
  const user = userEvent.setup();
  chats = [
    summary("old", "Older question", "2026-11-01T00:00:00Z"),
    summary("new", "Newest question", "2026-11-02T00:00:00Z"),
  ];
  const { router } = renderTab() as unknown as {
    router: { state: { location: { search: Record<string, unknown> } } };
  };
  await screen.findByRole("toolbar", { name: "Chat" });
  await selectOption(user, screen.getByRole("combobox", { name: "Chat" }), "old");
  await waitFor(() => expect(router.state.location.search).toMatchObject({ session: "old" }));
});

test("withChatsShowsTheNewestAndASelectListsTheOthers", async () => {
  const user = userEvent.setup();
  chats = [
    summary("old", "Older question", "2026-11-01T00:00:00Z"),
    summary("new", "Newest question", "2026-11-02T00:00:00Z"),
  ];
  renderTab();
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  expect(within(toolbar).getByRole("button", { name: "Newest question" })).toBeVisible();
  expect(screen.getByText(/does not start work/)).toBeInTheDocument();

  await selectOption(user, screen.getByRole("combobox", { name: "Chat" }), "old");
  expect(
    await within(await screen.findByRole("toolbar", { name: "Chat" })).findByRole("button", {
      name: "Older question",
    }),
  ).toBeVisible();
});

test("newChatReturnsToTheForm", async () => {
  const user = userEvent.setup();
  chats = [summary("new", "Newest question", "2026-11-02T00:00:00Z")];
  renderTab();
  await screen.findByRole("toolbar", { name: "Chat" });
  await user.click(screen.getByRole("button", { name: "New chat" }));
  expect(await screen.findByRole("textbox", { name: "Question" })).toBeInTheDocument();
  expect(screen.queryByRole("toolbar", { name: "Chat" })).not.toBeInTheDocument();
});

test("renameWorks", async () => {
  const user = userEvent.setup();
  chats = [summary("new", "Newest question", "2026-11-02T00:00:00Z")];
  renderTab();
  await user.click(await screen.findByRole("button", { name: "Newest question" }));
  const input = screen.getByRole("textbox", { name: "Chat title" });
  await user.clear(input);
  await user.type(input, "Ore{Enter}");
  await waitFor(() => expect(renames).toEqual([{ title: "Ore" }]));
});

test("deleteStaysOnTheTabAndShowsTheForm", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "confirm").mockReturnValue(true);
  chats = [summary("new", "Newest question", "2026-11-02T00:00:00Z")];
  const { router } = renderTab() as unknown as {
    router: { state: { location: { pathname: string } } };
  };
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  chats = [];
  await user.click(within(toolbar).getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(deletes).toEqual(["new"]));
  expect(await screen.findByRole("textbox", { name: "Question" })).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
});

test("withoutARepositoryTheTabSaysTheAgentReadsTheTaskOnly", async () => {
  withRepository("");
  renderTab();
  expect(
    await screen.findByText(
      "This project has no repository. The agent reads and writes its tasks only.",
    ),
  ).toBeInTheDocument();
  expect(
    await screen.findByText("Ask: the agent reads this task and does not start work."),
  ).toBeInTheDocument();
  expect(screen.queryByText(/and the repository/)).not.toBeInTheDocument();
  expect(screen.queryByText(/Set the repository path in Settings/)).not.toBeInTheDocument();
  await waitFor(() => expect(screen.getByRole("textbox", { name: "Question" })).toBeEnabled());
});

test("unavailableAgentSessionsShowTheReason", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: false, reason: "claude is not installed" }),
    ),
  );
  renderTab();
  expect(await screen.findByText("claude is not installed")).toBeInTheDocument();
});
