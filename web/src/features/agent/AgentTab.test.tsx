import { QueryClient } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test, vi } from "vitest";
import type { AgentEvent, AgentSession } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentTab } from "./AgentTab";
import { needsOlder } from "./needsOlder";
import type { TimelineItem } from "./timeline";

const state = vi.hoisted(() => ({
  value: "running",
  detail: "",
  events: [] as unknown[],
  real: false,
}));

const session = (value: string) =>
  ({
    id: "s1",
    state: value,
    state_detail: state.detail,
    worktree_path: "/w",
    created_at: "2026-10-31T00:00:00Z",
  }) as AgentSession;

vi.mock("../../api/queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/queries")>()),
  useTask: () => ({ data: { agent_sessions: [session(state.value)] } }),
}));
vi.mock("./useAgentStream", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./useAgentStream")>();
  return {
    useAgentStream: (sessionId: string) =>
      state.real
        ? actual.useAgentStream(sessionId)
        : {
            events: state.events,
            session: session(state.value),
            connected: true,
            loaded: true,
            hasOlder: false,
            loadingOlder: false,
            loadOlder: () => {},
          },
  };
});

let changesCalls = 0;
beforeEach(() => {
  state.events = [];
  state.detail = "";
  state.real = false;
  changesCalls = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({ five_hour: null, seven_day: null, received_at: null }),
    ),
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: true, reason: "" }),
    ),
    http.get("*/api/v1/agent-sessions/s1", () => HttpResponse.json(session(state.value))),
    http.get("*/api/v1/agent-sessions/s1/changes", () => {
      changesCalls++;
      return HttpResponse.json({ changes: [] });
    }),
  );
});

test.each([
  ["running", true],
  ["requires_action", true],
  ["idle", false],
  ["failed", false],
  ["finished", false],
])("interruptVisibleOnlyWhileWorking %s", (value, visible) => {
  state.value = value;
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(screen.queryByRole("button", { name: "Interrupt" }) !== null).toBe(visible);
});

test("refetchesChangesOnTurnEnd", async () => {
  state.value = "idle";
  const view = renderWithProviders(<AgentTab taskId="T-1" />);
  await waitFor(() => expect(changesCalls).toBe(1));

  state.events = [{ seq: 1, type: "assistant", source: "claude", payload: {} } as AgentEvent];
  view.rerender(<AgentTab taskId="T-1" />);
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(changesCalls).toBe(1);

  state.events = [
    ...state.events,
    { seq: 2, type: "result/success", source: "claude", payload: {} } as AgentEvent,
  ];
  view.rerender(<AgentTab taskId="T-1" />);
  await waitFor(() => expect(changesCalls).toBe(2));
});

test("refreshesTaskListOnStateChange", async () => {
  state.value = "starting";
  const invalidate = vi.spyOn(QueryClient.prototype, "invalidateQueries");
  const view = renderWithProviders(<AgentTab taskId="T-1" />);
  await new Promise((resolve) => setTimeout(resolve, 50));
  const listCalls = () =>
    invalidate.mock.calls.filter(([filters]) => filters?.queryKey?.[0] === "tasks").length;
  expect(listCalls()).toBe(0);

  state.value = "idle";
  view.rerender(<AgentTab taskId="T-1" />);
  await waitFor(() => expect(listCalls()).toBe(1));
  invalidate.mockRestore();
});

test("labelsAPendingQuestion", async () => {
  state.value = "requires_action";
  state.events = [
    {
      seq: 1,
      source: "claude",
      type: "control_request/can_use_tool",
      payload: {
        type: "control_request",
        request_id: "r1",
        request: {
          subtype: "can_use_tool",
          tool_name: "AskUserQuestion",
          input: { questions: [] },
        },
      },
    } as AgentEvent,
  ];
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(await screen.findByText("Question", { selector: "span" })).toBeInTheDocument();
});

test("messageBoxHiddenWhenUnavailable", async () => {
  state.value = "idle";
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: false, reason: "claude not found", finish_available: true }),
    ),
  );
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(await screen.findByText("claude not found")).toBeInTheDocument();
  expect(screen.queryByRole("textbox", { name: "Message to the agent" })).not.toBeInTheDocument();
});

test.each([
  ["starting", "Starting…"],
  ["running", "Working…"],
  ["requires_action", "Waiting for your approval"],
])("activityBarShowsText %s", (value, text) => {
  state.value = value;
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(screen.getByText(text)).toBeInTheDocument();
});

test("activityBarNamesAPendingQuestion", () => {
  state.value = "requires_action";
  state.events = [
    {
      seq: 1,
      source: "claude",
      type: "control_request/can_use_tool",
      payload: {
        type: "control_request",
        request_id: "r1",
        request: {
          subtype: "can_use_tool",
          tool_name: "AskUserQuestion",
          input: { questions: [] },
        },
      },
    } as AgentEvent,
  ];
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(screen.getByText("Waiting for your answer")).toBeInTheDocument();
});

test.each(["idle", "stopped", "failed", "finished"])("activityBarKeepsMetersWhen %s", (value) => {
  state.value = value;
  renderWithProviders(<AgentTab taskId="T-1" />);
  const bar = screen.getByRole("status", { name: "Agent activity" });
  expect(within(bar).getByText(/^Ctx/)).toBeInTheDocument();
  expect(within(bar).queryByText("Working…")).not.toBeInTheDocument();
  expect(within(bar).queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
});

test("interruptSitsInTheActivityBar", () => {
  state.value = "running";
  renderWithProviders(<AgentTab taskId="T-1" />);
  const bar = screen.getByRole("status", { name: "Agent activity" });
  expect(within(bar).getByRole("button", { name: "Interrupt" })).toBeInTheDocument();
  expect(
    within(screen.getByRole("toolbar", { name: "Agent session" })).queryByRole("button", {
      name: "Interrupt",
    }),
  ).not.toBeInTheDocument();
});

test("startingBarHasNoInterrupt", () => {
  state.value = "starting";
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(screen.queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
});

test.each([
  ["idle", true],
  ["running", false],
  ["requires_action", false],
  ["starting", false],
  ["stopped", false],
  ["failed", false],
  ["finished", false],
])("restartVisibleOnlyWhenIdle %s", (value, visible) => {
  state.value = value;
  renderWithProviders(<AgentTab taskId="T-1" />);
  const bar = screen.getByRole("status", { name: "Agent activity" });
  expect(within(bar).queryByRole("button", { name: "Restart" }) !== null).toBe(visible);
});

test("restartButtonReturnsWhenSessionBecomesIdle", () => {
  state.value = "starting";
  const view = renderWithProviders(<AgentTab taskId="T-1" />);
  expect(screen.queryByRole("button", { name: "Restart" })).not.toBeInTheDocument();
  state.value = "idle";
  view.rerender(<AgentTab taskId="T-1" />);
  expect(screen.getByRole("button", { name: "Restart" })).toBeInTheDocument();
  expect(screen.queryByText("Starting…")).not.toBeInTheDocument();
});

test("restartPostsWithoutWaitingForTheTurn", async () => {
  state.value = "idle";
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/restart", async ({ request }) => {
      bodies.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<AgentTab taskId="T-1" />);
  await userEvent.click(screen.getByRole("button", { name: "Restart" }));
  await waitFor(() => expect(bodies).toEqual([{ after_turn: false }]));
});

const pendingCard = {
  kind: "card",
  key: "card-1",
  seq: 1,
  pending: true,
  toolName: "Bash",
} as unknown as TimelineItem;

const assistant = (seq: number, usage: boolean): AgentEvent =>
  ({
    seq,
    source: "claude",
    type: "assistant",
    payload: {
      type: "assistant",
      message: usage
        ? { usage: { input_tokens: 10, output_tokens: 5 }, content: [] }
        : { content: [] },
    },
  }) as unknown as AgentEvent;

const result = {
  seq: 2,
  source: "claude",
  type: "result/success",
  payload: { modelUsage: { m: { contextWindow: 200000 } } },
} as unknown as AgentEvent;
const meter = [assistant(1, true), result];

test.each([
  ["requires_action", [], meter, true],
  ["requires_action", [pendingCard], meter, false],
  ["idle", [], meter, false],
  ["idle", [], [], true],
] as [string, TimelineItem[], AgentEvent[], boolean][])(
  "needsOlder %s",
  (value, items, events, want) => {
    expect(needsOlder(items, events, value)).toBe(want);
  },
);

test("loadsOlderUntilPendingCardFound", async () => {
  state.real = true;
  state.value = "requires_action";
  // Pin the scroll position away from the top so the Timeline's own loading
  // never fires and only the pending-card rule can fetch the older page.
  const scrollTop = Object.getOwnPropertyDescriptor(Element.prototype, "scrollTop");
  Object.defineProperty(Element.prototype, "scrollTop", {
    configurable: true,
    get: () => 1000,
    set: () => {},
  });
  try {
    const subagentText = (seq: number) => ({
      seq,
      session_id: "s1",
      source: "claude",
      type: "assistant",
      payload: {
        type: "assistant",
        parent_tool_use_id: "toolu_x",
        message: { content: [{ type: "text", text: `sub ${seq}` }] },
      },
      created_at: "2026-10-31T00:00:00Z",
    });
    const first = Array.from({ length: 200 }, (_, i) => subagentText(301 + i));
    const older = [
      {
        seq: 150,
        session_id: "s1",
        source: "claude",
        type: "control_request/can_use_tool",
        payload: {
          type: "control_request",
          request_id: "r1",
          request: { subtype: "can_use_tool", tool_name: "Bash", input: { command: "ls" } },
        },
        created_at: "2026-10-31T00:00:00Z",
      },
    ];
    const befores: (string | null)[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        const params = new URL(request.url).searchParams;
        befores.push(params.get("before"));
        return HttpResponse.json({ events: params.get("before") === null ? first : older });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );
    renderWithProviders(<AgentTab taskId="T-1" />);
    expect(await screen.findByRole("button", { name: "Allow" })).toBeInTheDocument();
    expect(befores[1]).toBe("301");
  } finally {
    // Restore even when an assertion fails, or later tests inherit the pin.
    if (scrollTop) Object.defineProperty(Element.prototype, "scrollTop", scrollTop);
  }
});

test("jobHistoryOpensFromTheToolbar", async () => {
  state.value = "idle";
  server.use(
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [
          {
            id: "j1",
            task_id: "T-1",
            kind: "finish",
            state: "succeeded",
            error: "",
            created_at: "2026-10-31T00:00:00Z",
          },
        ],
      }),
    ),
  );
  const user = userEvent.setup();
  renderWithProviders(<AgentTab taskId="T-1" />);
  const toolbar = screen.getByRole("toolbar", { name: "Agent session" });
  await user.click(await within(toolbar).findByRole("button", { name: "Job history (1)" }));
  expect(await screen.findByRole("listitem")).toHaveTextContent("finish");
});

test("showsWhyTheSessionFailed", () => {
  state.value = "failed";
  state.detail = "create worktree: the repository has no commits";
  renderWithProviders(<AgentTab taskId="MOD-1" />);
  expect(screen.getByRole("alert")).toHaveTextContent(
    "Session failed: create worktree: the repository has no commits",
  );
});

test("showsNoFailureNoteWithoutADetail", () => {
  state.value = "failed";
  renderWithProviders(<AgentTab taskId="MOD-1" />);
  expect(screen.queryByText(/Session failed/)).not.toBeInTheDocument();
});
