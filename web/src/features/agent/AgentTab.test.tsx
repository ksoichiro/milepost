import { QueryClient } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test, vi } from "vitest";
import type { AgentEvent, AgentSession } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentTab } from "./AgentTab";

const state = vi.hoisted(() => ({ value: "running", events: [] as unknown[] }));

const session = (value: string) =>
  ({
    id: "s1",
    state: value,
    worktree_path: "/w",
    created_at: "2026-10-31T00:00:00Z",
  }) as AgentSession;

vi.mock("../../api/queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/queries")>()),
  useTask: () => ({ data: { agent_sessions: [session(state.value)] } }),
}));
vi.mock("./useAgentStream", () => ({
  useAgentStream: () => ({
    events: state.events,
    session: session(state.value),
    connected: true,
  }),
}));

let changesCalls = 0;
beforeEach(() => {
  state.events = [];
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
