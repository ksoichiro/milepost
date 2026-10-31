import { render, screen, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { Timeline } from "./ConversationTimeline";
import type { TimelineItem } from "./timeline";

const tool: TimelineItem = {
  kind: "tool",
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
  render(<Timeline items={[{ kind: "text", seq: 1, text: "Hello **bold** world" }]} />);
  expect(screen.getByText("bold").tagName).toBe("STRONG");
});

test("expandsTool", async () => {
  render(<Timeline items={[tool]} />);
  expect(screen.queryByText("all green")).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: /Bash/ }));
  expect(screen.getByText("all green")).toBeInTheDocument();
});

test("showsTurnDuration", () => {
  render(
    <Timeline
      items={[
        { kind: "turn", seq: 1, durationMs: 65_000 },
        { kind: "turn", seq: 2, durationMs: 12_000 },
      ]}
    />,
  );
  expect(screen.getByText(/1m 5s/)).toBeInTheDocument();
  expect(screen.getByText(/12s/)).toBeInTheDocument();
});

function geometry(el: HTMLElement, scrollHeight: number, clientHeight: number) {
  Object.defineProperty(el, "scrollHeight", { configurable: true, value: scrollHeight });
  Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight });
}

const first: TimelineItem = { kind: "text", seq: 1, text: "a" };
const second: TimelineItem = { kind: "text", seq: 2, text: "b" };

test("keepsBottomWhileFollowing", () => {
  const { rerender } = render(<Timeline items={[first]} />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  // Within 40px of the bottom: still following.
  el.scrollTop = 670;
  fireEvent.scroll(el);
  rerender(<Timeline items={[first, second]} />);
  expect(el.scrollTop).toBe(1000);
});

test("stopsFollowingWhenScrolledUp", () => {
  const { rerender } = render(<Timeline items={[first]} />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  el.scrollTop = 100;
  fireEvent.scroll(el);
  rerender(<Timeline items={[first, second]} />);
  expect(el.scrollTop).toBe(100);
  // Back at the bottom: following resumes.
  el.scrollTop = 700;
  fireEvent.scroll(el);
  rerender(<Timeline items={[first, second, { kind: "text", seq: 3, text: "c" }]} />);
  expect(el.scrollTop).toBe(1000);
});
