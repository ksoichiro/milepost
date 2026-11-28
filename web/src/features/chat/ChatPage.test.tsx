import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { AgentSession } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";
import { ChatPage } from "./ChatPage";

const chat = {
  id: "c1",
  kind: "chat",
  task_id: null,
  project_id: "01PROJMOD",
  title: "How does refine start",
  done: false,
  state: "requires_action",
  attention: "",
  worktree_path: "",
  preview_url: null,
  resume_at: null,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z",
} as unknown as AgentSession;

const permission = {
  seq: 1,
  session_id: "c1",
  source: "claude",
  type: "control_request/can_use_tool",
  payload: {
    type: "control_request",
    request_id: "r1",
    request: { subtype: "can_use_tool", tool_name: "Bash", input: { command: "git log" } },
  },
  created_at: "2026-11-01T00:00:00Z",
};

let renames: unknown[] = [];
let deletes = 0;
let answers: unknown[] = [];

beforeEach(() => {
  renames = [];
  deletes = 0;
  answers = [];
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({ five_hour: null, seven_day: null, received_at: null }),
    ),
    http.get("*/api/v1/agent-sessions/c1", () => HttpResponse.json(chat)),
    http.get("*/api/v1/agent-sessions/c1/events", () =>
      HttpResponse.json({ events: [permission] }),
    ),
    http.get("*/api/v1/agent-sessions/c1/stream", () => new Promise<Response>(() => {})),
    http.get("*/api/v1/projects/MOD/chats", () => HttpResponse.json({ items: [] })),
    http.patch("*/api/v1/agent-sessions/c1", async ({ request }) => {
      renames.push(await request.json());
      return HttpResponse.json(chat);
    }),
    http.delete("*/api/v1/agent-sessions/c1", () => {
      deletes++;
      return new HttpResponse(null, { status: 204 });
    }),
    http.post("*/api/v1/agent-sessions/c1/answers", async ({ request }) => {
      answers.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
});

afterEach(() => {
  vi.restoreAllMocks();
});

// renderWithProviders types its result as a union; with a route it always
// carries the router.
function withRouter<T extends object>(view: T): Extract<T, { router: unknown }> {
  if (!("router" in view)) throw new Error("rendered without a router");
  return view as Extract<T, { router: unknown }>;
}

function renderPage() {
  return withRouter(
    renderWithProviders(<ChatPage prefix="MOD" sessionId="c1" />, { route: "/p/MOD/ask/c1" }),
  );
}

test("toolbarShowsTitleStateAndDeleteOnly", async () => {
  renderPage();
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  expect(within(toolbar).getByRole("button", { name: "How does refine start" })).toBeVisible();
  expect(within(toolbar).getByText("Approval needed")).toBeInTheDocument();
  expect(within(toolbar).getByRole("button", { name: "Delete" })).toBeInTheDocument();
  for (const name of ["Preview", "Copy path", "Changes", "Merge and finish"]) {
    expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name })).not.toBeInTheDocument();
  }
});

test("copyLinkWritesTheChatUrl", async () => {
  const user = userEvent.setup();
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderPage();
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  await user.click(within(toolbar).getByRole("button", { name: "Copy link" }));
  expect(writeText).toHaveBeenCalledWith(`${window.location.origin}/p/MOD/ask/c1`);
});

test("markDoneSendsDone", async () => {
  const user = userEvent.setup();
  renderPage();
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  await user.click(within(toolbar).getByRole("button", { name: "Mark done" }));
  await waitFor(() => expect(renames).toEqual([{ done: true }]));
});

test("aDoneChatOffersReopen", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/c1", () =>
      HttpResponse.json({ ...chat, done: true, state: "stopped" }),
    ),
  );
  renderPage();
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  expect(within(toolbar).getByRole("button", { name: "Reopen" })).toBeInTheDocument();
  expect(within(toolbar).getByText("Done")).toBeInTheDocument();
});

test("clickingTheTitleRenames", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: "How does refine start" }));
  const input = screen.getByRole("textbox", { name: "Chat title" });
  await user.clear(input);
  await user.type(input, "Refine start{Enter}");
  await waitFor(() => expect(renames).toEqual([{ title: "Refine start" }]));
});

test("escapeCancelsTheRename", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: "How does refine start" }));
  await user.type(screen.getByRole("textbox", { name: "Chat title" }), "x{Escape}");
  expect(screen.queryByRole("textbox", { name: "Chat title" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "How does refine start" })).toBeInTheDocument();
  expect(renames).toEqual([]);
});

test("deleteConfirmsAndGoesBackToTheList", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "confirm").mockReturnValue(true);
  const { router } = renderPage();
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  await user.click(within(toolbar).getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(deletes).toBe(1));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
});

test("aPendingPermissionIsAnswerable", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: "Allow" }));
  await waitFor(() =>
    expect(answers).toEqual([expect.objectContaining({ request_id: "r1", behavior: "allow" })]),
  );
});

test("phoneShowsABackArrowToTheList", async () => {
  mockViewport(390);
  renderPage();
  const back = await screen.findByRole("link", { name: "Back to chats" });
  expect(back).toHaveAttribute("href", "/p/MOD/ask");
});
