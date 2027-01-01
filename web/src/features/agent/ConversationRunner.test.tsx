import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test, vi } from "vitest";
import type { AgentSession } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { serveWaitingSession } from "../../test/runners";
import { server } from "../../test/server";
import { Conversation } from "./Conversation";

const live = vi.hoisted(() => ({ session: {} as unknown }));

vi.mock("./useAgentStream", () => ({
  useAgentStream: () => ({
    events: [],
    session: live.session,
    connected: true,
    loaded: true,
    hasOlder: false,
    loadingOlder: false,
    loadOlder: () => {},
  }),
}));

const session = (state: string, runner_id: string) =>
  ({
    id: "s1",
    state,
    runner_id,
    state_detail: "",
    worktree_path: "/w",
    created_at: "2026-10-31T00:00:00Z",
  }) as AgentSession;

function show(initial: AgentSession) {
  live.session = initial;
  renderWithProviders(<Conversation initial={initial} toolbar={() => null} />);
}

beforeEach(() => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({ five_hour: null, seven_day: null, received_at: null }),
    ),
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: true, reason: "" }),
    ),
    http.get("*/api/v1/agent-sessions/s1/messages", () => HttpResponse.json({ messages: [] })),
  );
});

test("anOnlineRunnerIsNamedNextToTheUsage", async () => {
  const running = session("running", "id-studio");
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json({ ...running, runner: "studio" }),
    ),
  );
  show(running);
  const bar = screen.getByRole("status", { name: "Agent activity" });
  expect(await within(bar).findByText("studio")).toBeInTheDocument();
  expect(bar).toHaveTextContent("Working…");
});

test("aSessionOnThisServerNamesNoRunner", async () => {
  let asked = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () => {
      asked++;
      return HttpResponse.json({ ...session("idle", "local"), runner: "local" });
    }),
  );
  show(session("idle", "local"));
  await screen.findByRole("button", { name: "Restart" });
  expect(screen.queryByText("This server")).toBeNull();
  expect(asked).toBe(0);
});

test("aStartThatWaitsSaysWhyAndCanBeCanceled", async () => {
  const user = userEvent.setup();
  let stopped = 0;
  serveWaitingSession(session("starting", ""));
  server.use(
    http.post("*/api/v1/agent-sessions/s1/stop", () => {
      stopped++;
      return HttpResponse.json(session("finished", ""));
    }),
  );
  show(session("starting", ""));
  expect(
    await screen.findByText(/Waiting for a runner\. studio is offline since/),
  ).toBeInTheDocument();
  expect(screen.queryByText("Starting…")).toBeNull();
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(stopped).toBe(1));
});

test("anOfflineSessionSaysSoAndKeepsItsMessagesWithdrawable", async () => {
  const user = userEvent.setup();
  serveWaitingSession(session("running", "id-studio"));
  let messages = [
    { id: "m1", text: "first", image_ids: [], created_at: "2026-12-01T06:00:00Z" },
    { id: "m2", text: "", image_ids: ["i1", "i2"], created_at: "2026-12-01T06:01:00Z" },
  ];
  server.use(
    http.get("*/api/v1/agent-sessions/s1/messages", () => HttpResponse.json({ messages })),
    http.delete("*/api/v1/agent-sessions/s1/messages/:id", ({ params }) => {
      messages = messages.filter((message) => message.id !== params.id);
      return new HttpResponse(null, { status: 204 });
    }),
  );
  show(session("running", "id-studio"));
  expect(await screen.findByText("Runner offline")).toBeInTheDocument();
  // The agent can be there without its runner, so not every message waits.
  expect(
    screen.getByText(
      /Messages are delivered at once while the agent can be reached\. Otherwise they wait until studio is back\./,
    ),
  ).toBeInTheDocument();
  expect(await screen.findByText("Waiting for the agent on studio")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Interrupt" })).toBeNull();
  expect(await screen.findByText("2 images")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Withdraw first" }));
  await waitFor(() => expect(screen.queryByText("first")).toBeNull());
  expect(screen.getByRole("button", { name: "Withdraw 2 images" })).toBeInTheDocument();
});

test("theUsageIsOfTheRunnerTheSessionIsOn", async () => {
  const running = { ...session("running", "id-studio"), backend: "codex" } as AgentSession;
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json({ ...running, runner: "studio" }),
    ),
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) => {
      const query = new URL(request.url).searchParams;
      const here = query.get("runner_id") === "id-studio" && query.get("backend") === "codex";
      return HttpResponse.json({
        five_hour: {
          utilization: here ? 0.42 : 0.9,
          resets_at: new Date(Date.now() + 3_600_000).toISOString(),
        },
        seven_day: null,
        received_at: new Date().toISOString(),
      });
    }),
  );
  show(running);
  expect(await screen.findByText("5h 42%")).toBeInTheDocument();
});
