import { waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import { renderWithProviders } from "../test/render";
import { server } from "../test/server";
import { useAppBadge } from "./useAppBadge";

function Probe() {
  useAppBadge();
  return null;
}

function item(badge: string, kind: string, prefix: string, n: number) {
  return {
    session_id: `s${n}`,
    display_id: kind === "chat" ? "" : `${prefix}-${n}`,
    project_prefix: prefix,
    title: "T",
    badge,
    kind,
  };
}

function stubBadging() {
  const set = vi.fn(async () => undefined);
  const clear = vi.fn(async () => undefined);
  vi.stubGlobal("navigator", { ...navigator, setAppBadge: set, clearAppBadge: clear });
  return { set, clear };
}

afterEach(() => vi.unstubAllGlobals());

test("sets the badge to the Needs you total across projects, tasks and chats", async () => {
  const { set } = stubBadging();
  server.use(
    http.get("*/api/v1/agent-sessions/attention", () =>
      HttpResponse.json({
        items: [
          item("needs_you", "task", "A", 1),
          item("failed", "task", "B", 2),
          item("needs_you", "chat", "B", 3),
          item("your_turn", "task", "A", 4),
          item("working", "task", "A", 5),
        ],
      }),
    ),
  );
  renderWithProviders(<Probe />);
  await waitFor(() => expect(set).toHaveBeenCalledWith(3));
});

test("clears the badge when nothing needs the owner", async () => {
  const { set, clear } = stubBadging();
  renderWithProviders(<Probe />);
  await waitFor(() => expect(clear).toHaveBeenCalled());
  expect(set).not.toHaveBeenCalled();
});

test("does nothing where the Badging API is missing", async () => {
  renderWithProviders(<Probe />);
  // No throw is the assertion; let the query settle.
  await new Promise((r) => setTimeout(r, 20));
});
