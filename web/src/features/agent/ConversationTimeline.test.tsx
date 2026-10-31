import { render, screen, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { Timeline } from "./ConversationTimeline";
import { buildTimeline, type TimelineItem } from "./timeline";
import { ev } from "./timeline.fixtures";

const markdownRenders = vi.hoisted(() => ({ count: 0 }));
vi.mock("../task-detail/Markdown", async (importOriginal) => {
  const original = await importOriginal<typeof import("../task-detail/Markdown")>();
  return {
    Markdown: (props: Parameters<typeof original.Markdown>[0]) => {
      markdownRenders.count++;
      return original.Markdown(props);
    },
  };
});

const tool: TimelineItem = {
  kind: "tool",
  key: "tool-t1",
  seq: 2,
  id: "t1",
  name: "Bash",
  summary: "make ci",
  input: { command: "make ci" },
  result: "all green",
  isError: false,
  children: [],
};

test("rendersMarkdown", () => {
  render(
    <Timeline
      items={[{ kind: "text", key: "a", seq: 1, text: "Hello **bold** world" }]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(screen.getByText("bold").tagName).toBe("STRONG");
});

test("expandsTool", async () => {
  render(<Timeline items={[tool]} sessionState="running" sessionId="s1" />);
  expect(screen.queryByText("all green")).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: /Bash/ }));
  expect(screen.getByText("all green")).toBeInTheDocument();
});

test("showsTurnDuration", () => {
  render(
    <Timeline
      items={[
        { kind: "turn", key: "t1", seq: 1, durationMs: 65_000 },
        { kind: "turn", key: "t2", seq: 2, durationMs: 12_000 },
      ]}
      sessionState="idle"
      sessionId="s1"
    />,
  );
  expect(screen.getByText(/1m 5s/)).toBeInTheDocument();
  expect(screen.getByText(/12s/)).toBeInTheDocument();
});

function geometry(el: HTMLElement, scrollHeight: number, clientHeight: number) {
  Object.defineProperty(el, "scrollHeight", { configurable: true, value: scrollHeight });
  Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight });
}

const first: TimelineItem = { kind: "text", key: "a", seq: 1, text: "a" };
const second: TimelineItem = { kind: "text", key: "b", seq: 2, text: "b" };

test("keepsBottomWhileFollowing", () => {
  const { rerender } = render(<Timeline items={[first]} sessionState="running" sessionId="s1" />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  // Within 40px of the bottom: still following.
  el.scrollTop = 670;
  fireEvent.scroll(el);
  rerender(<Timeline items={[first, second]} sessionState="running" sessionId="s1" />);
  expect(el.scrollTop).toBe(1000);
});

test("stopsFollowingWhenScrolledUp", () => {
  const { rerender } = render(<Timeline items={[first]} sessionState="running" sessionId="s1" />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  el.scrollTop = 100;
  fireEvent.scroll(el);
  rerender(<Timeline items={[first, second]} sessionState="running" sessionId="s1" />);
  expect(el.scrollTop).toBe(100);
  // Back at the bottom: following resumes.
  el.scrollTop = 700;
  fireEvent.scroll(el);
  rerender(
    <Timeline
      items={[first, second, { kind: "text", key: "c", seq: 3, text: "c" }]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(el.scrollTop).toBe(1000);
});

test("twoTextBlocksOfOneEventShowWithoutKeyWarnings", () => {
  const error = vi.spyOn(console, "error").mockImplementation(() => {});
  const payload = {
    type: "assistant",
    parent_tool_use_id: null,
    message: {
      content: [
        { type: "text", text: "first block" },
        { type: "text", text: "second block" },
      ],
    },
  };
  const items = buildTimeline([ev(1, "claude", "assistant", payload)], "running", "/w");
  render(<Timeline items={items} sessionState="running" sessionId="s1" />);
  expect(screen.getByText("first block")).toBeInTheDocument();
  expect(screen.getByText("second block")).toBeInTheDocument();
  expect(error).not.toHaveBeenCalled();
  error.mockRestore();
});

test("unchangedItemsAreNotRerendered", () => {
  const { rerender } = render(<Timeline items={[first]} sessionState="running" sessionId="s1" />);
  const before = markdownRenders.count;
  // A rebuilt copy of the same item, plus a new one.
  rerender(<Timeline items={[{ ...first }, second]} sessionState="running" sessionId="s1" />);
  expect(markdownRenders.count - before).toBe(1);
});

test("toolWithoutResultIsRunningOnlyWhileLive", () => {
  const open = { ...tool, result: undefined };
  const { rerender } = render(<Timeline items={[open]} sessionState="running" sessionId="s1" />);
  expect(screen.getByText("running")).toBeInTheDocument();
  rerender(<Timeline items={[open]} sessionState="failed" sessionId="s1" />);
  expect(screen.getByText("no result")).toBeInTheDocument();
});

test("answeredCardCollapsesToOneLine", () => {
  const card = {
    kind: "card" as const,
    key: "card-r1",
    seq: 1,
    requestId: "r1",
    toolName: "Bash",
    input: { command: "ls" },
    pending: true,
  };
  render(
    <Timeline
      items={[{ ...card, pending: false, answer: { behavior: "deny", text: "no" } }]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(screen.getByText("denied: no")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Allow" })).not.toBeInTheDocument();
});
