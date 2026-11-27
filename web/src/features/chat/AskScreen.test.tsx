import { screen } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test } from "vitest";
import { renderApp, renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";
import { AskScreen } from "./AskScreen";

beforeEach(() => {
  server.use(http.get("*/api/v1/projects/MOD/chats", () => HttpResponse.json({ items: [] })));
});

function renderScreen(composing: boolean, sessionId?: string) {
  renderWithProviders(
    <AskScreen prefix="MOD" sessionId={sessionId} composing={composing} chat={<p>the chat</p>} />,
    { route: "/p/MOD/ask" },
  );
}

test("desktopShowsTheListBesideTheForm", async () => {
  renderScreen(false);
  expect(await screen.findByRole("button", { name: "New chat" })).toBeInTheDocument();
  expect(
    await screen.findByRole("region", { name: "Ask about Minecraft mod project" }),
  ).toBeInTheDocument();
});

test("desktopShowsTheOpenChatBesideTheList", async () => {
  renderScreen(false, "c1");
  expect(await screen.findByRole("button", { name: "New chat" })).toBeInTheDocument();
  expect(screen.getByText("the chat")).toBeInTheDocument();
  expect(
    screen.queryByRole("region", { name: "Ask about Minecraft mod project" }),
  ).not.toBeInTheDocument();
});

test("phoneShowsTheListAlone", async () => {
  mockViewport(390);
  renderScreen(false);
  const fab = await screen.findByRole("button", { name: "New chat" });
  expect(fab).toHaveAttribute("data-fab");
  expect(
    screen.queryByRole("region", { name: "Ask about Minecraft mod project" }),
  ).not.toBeInTheDocument();
});

test("phoneShowsTheFormAlone", async () => {
  mockViewport(390);
  renderScreen(true);
  expect(
    await screen.findByRole("region", { name: "Ask about Minecraft mod project" }),
  ).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "New chat" })).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Back to chats" })).toHaveAttribute("href", "/p/MOD/ask");
});

test("phoneShowsTheChatAlone", async () => {
  mockViewport(390);
  renderScreen(false, "c1");
  expect(await screen.findByText("the chat")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "New chat" })).not.toBeInTheDocument();
});

test("routesOpenTheFormAndAChat", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/c1", () =>
      HttpResponse.json({
        id: "c1",
        kind: "chat",
        title: "Routed chat",
        state: "idle",
        attention: "",
        worktree_path: "",
        resume_at: null,
        created_at: "2026-11-01T00:00:00Z",
      }),
    ),
    http.get("*/api/v1/agent-sessions/c1/events", () => HttpResponse.json({ events: [] })),
    http.get("*/api/v1/agent-sessions/c1/stream", () => new Promise<Response>(() => {})),
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({ five_hour: null, seven_day: null, received_at: null }),
    ),
  );
  const { router } = renderApp("/p/MOD/ask");
  expect(
    await screen.findByRole("region", { name: "Ask about Minecraft mod project" }),
  ).toBeInTheDocument();

  await router.navigate({
    to: "/p/$prefix/ask/$sessionId",
    params: { prefix: "MOD", sessionId: "c1" },
  });
  expect(await screen.findByRole("button", { name: "Routed chat" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "New chat" })).toBeInTheDocument();
});
