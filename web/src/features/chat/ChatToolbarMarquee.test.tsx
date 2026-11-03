import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { AgentSession } from "../../api/types";
import { marqueeKeyframes } from "../../lib/marquee";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { ChatPage } from "./ChatPage";

const chat = {
  id: "c1",
  kind: "chat",
  task_id: null,
  project_id: "01PROJMOD",
  title: "A chat title that is much too long for the toolbar",
  done: false,
  state: "idle",
  attention: "",
  worktree_path: "",
  preview_url: null,
  resume_at: null,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z",
} as unknown as AgentSession;

// jsdom has no layout, so the title button's widths are stubbed: the text is
// `scrollWidth` wide in a button `clientWidth` wide.
let scrollWidth = 0;
let clientWidth = 0;
const animate = vi.fn(() => ({ cancel: vi.fn() }));
const originalMatchMedia = window.matchMedia;

beforeEach(() => {
  scrollWidth = 0;
  clientWidth = 0;
  animate.mockClear();
  vi.spyOn(HTMLButtonElement.prototype, "scrollWidth", "get").mockImplementation(() => scrollWidth);
  vi.spyOn(HTMLButtonElement.prototype, "clientWidth", "get").mockImplementation(() => clientWidth);
  Reflect.set(Element.prototype, "animate", animate);
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () =>
      HttpResponse.json({ five_hour: null, seven_day: null, received_at: null }),
    ),
    http.get("*/api/v1/agent-sessions/c1", () => HttpResponse.json(chat)),
    http.get("*/api/v1/agent-sessions/c1/events", () => HttpResponse.json({ events: [] })),
    http.get("*/api/v1/agent-sessions/c1/stream", () => new Promise<Response>(() => {})),
    http.get("*/api/v1/projects/MOD/chats", () => HttpResponse.json({ items: [] })),
  );
});

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(Element.prototype, "animate");
  if (originalMatchMedia === undefined) Reflect.deleteProperty(window, "matchMedia");
  else window.matchMedia = originalMatchMedia;
});

async function openChat() {
  renderWithProviders(<ChatPage prefix="MOD" sessionId="c1" />, { route: "/p/MOD/ask/c1" });
  const toolbar = await screen.findByRole("toolbar", { name: "Chat" });
  const title = await screen.findByRole("button", { name: chat.title });
  return { toolbar, title };
}

function marquee(toolbar: HTMLElement) {
  return toolbar.querySelector("[data-marquee]");
}

test("aChatTitleWiderThanTheToolbarScrollsInAMarquee", async () => {
  scrollWidth = 500;
  clientWidth = 300;
  const { toolbar } = await openChat();

  const shown = marquee(toolbar);
  expect(shown).not.toBeNull();
  expect(shown).toHaveAttribute("aria-hidden", "true");
  expect(shown).toHaveTextContent(chat.title);
  expect(animate).toHaveBeenCalledTimes(1);
  expect(animate.mock.calls[0]).toEqual([
    marqueeKeyframes(200),
    expect.objectContaining({ iterations: Infinity }),
  ]);
});

test("aChatTitleThatFitsDoesNotMove", async () => {
  scrollWidth = 300;
  clientWidth = 300;
  const { toolbar } = await openChat();

  expect(marquee(toolbar)).toBeNull();
  expect(animate).not.toHaveBeenCalled();
});

test("renamingStopsTheMarqueeAndItReturnsAfterwards", async () => {
  const user = userEvent.setup();
  scrollWidth = 500;
  clientWidth = 300;
  const { toolbar, title } = await openChat();
  const animation = animate.mock.results[0]?.value as { cancel: () => void };

  await user.click(title);
  expect(screen.getByRole("textbox", { name: "Chat title" })).toBeInTheDocument();
  expect(marquee(toolbar)).toBeNull();
  expect(animation.cancel).toHaveBeenCalled();

  await user.keyboard("{Escape}");
  expect(marquee(toolbar)).not.toBeNull();
});

test("reducedMotionLeavesTheChatTitleStill", async () => {
  window.matchMedia = ((query: string) =>
    ({
      media: query,
      matches: query.includes("prefers-reduced-motion"),
      addEventListener: () => {},
      removeEventListener: () => {},
    }) as unknown as MediaQueryList) as typeof window.matchMedia;
  scrollWidth = 500;
  clientWidth = 300;
  const { toolbar } = await openChat();

  expect(marquee(toolbar)).toBeNull();
  expect(animate).not.toHaveBeenCalled();
});
