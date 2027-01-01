import { render, screen, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { Timeline } from "./ConversationTimeline";
import type { ComponentProps } from "react";
import { buildTimeline, omittedNote, type TimelineItem } from "./timeline";
import { ev } from "./timeline.fixtures";
import { renderWithProviders } from "../../test/render";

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

vi.mock("./AgentImage", () => ({
  AgentImage: ({ id }: { id: string }) => <img alt={`image ${id}`} />,
}));

// Props the older-page paging needs; most tests do not care about it.
function T(props: Partial<ComponentProps<typeof Timeline>> & { items: TimelineItem[] }) {
  return (
    <Timeline
      sessionState="running"
      sessionId="s1"
      loaded
      hasOlder={false}
      loadingOlder={false}
      onNeedOlder={() => {}}
      {...props}
    />
  );
}

const tool: TimelineItem = {
  kind: "tool",
  key: "tool-t1",
  seq: 2,
  id: "t1",
  name: "Bash",
  summary: "make ci",
  input: { command: "make ci" },
  result: "all green",
  resultImages: [],
  isError: false,
  children: [],
};

test("rendersMarkdown", () => {
  render(
    <T
      items={[{ kind: "text", key: "a", seq: 1, text: "Hello **bold** world" }]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(screen.getByText("bold").tagName).toBe("STRONG");
});

test("showsAPlainNoteInPlaceOfOmittedText", () => {
  render(
    <T
      items={[{ kind: "text", key: "a", seq: 1, text: omittedNote }]}
      sessionState="finished"
      sessionId="s1"
    />,
  );
  expect(screen.getByText("Omitted after the retention period")).toBeInTheDocument();
  expect(screen.queryByText(omittedNote)).not.toBeInTheDocument();
});

test("showsTheImagesOfAToolResultWhenOpened", async () => {
  const withImages: TimelineItem = {
    ...tool,
    name: "Read",
    resultImages: [{ id: "a.png", mediaType: "image/png" }],
  };
  render(<T items={[withImages]} />);
  expect(screen.queryByRole("img", { name: "image a.png" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: /Read/ }));
  expect(screen.getByRole("img", { name: "image a.png" })).toBeInTheDocument();
});

test("expandsTool", async () => {
  render(<T items={[tool]} sessionState="running" sessionId="s1" />);
  expect(screen.queryByText("all green")).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: /Bash/ }));
  expect(screen.getByText("all green")).toBeInTheDocument();
});

test("updatesToolSummaryForSameKey", () => {
  const { rerender } = render(<T items={[tool]} />);
  rerender(<T items={[{ ...tool, summary: "relative/path" }]} />);
  expect(screen.getByText("relative/path")).toBeInTheDocument();
});

test("showsTurnDuration", () => {
  render(
    <T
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

test("showsEventTimeOnToolAndTurn", () => {
  const at = new Date(2020, 0, 2, 3, 4, 5).toISOString();
  render(
    <T
      items={[
        { ...tool, at },
        { kind: "turn", key: "t1", seq: 3, at, durationMs: 1000 },
      ]}
    />,
  );
  expect(screen.getAllByText("2020-01-02 03:04:05")).toHaveLength(2);
});

function geometry(el: HTMLElement, scrollHeight: number, clientHeight: number) {
  Object.defineProperty(el, "scrollHeight", { configurable: true, value: scrollHeight });
  Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight });
}

const first: TimelineItem = { kind: "text", key: "a", seq: 1, text: "a" };
const second: TimelineItem = { kind: "text", key: "b", seq: 2, text: "b" };

test("keepsBottomWhileFollowing", () => {
  const { rerender } = render(<T items={[first]} sessionState="running" sessionId="s1" />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  // Within 40px of the bottom: still following.
  el.scrollTop = 670;
  fireEvent.scroll(el);
  rerender(<T items={[first, second]} sessionState="running" sessionId="s1" />);
  expect(el.scrollTop).toBe(1000);
});

test("repinsWhenContentGrowsWhileFollowing", () => {
  let notify: () => void = () => {};
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        notify = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
  try {
    render(<T items={[first]} sessionState="running" sessionId="s1" />);
    const el = screen.getByTestId("timeline");
    geometry(el, 1000, 300);
    el.scrollTop = 670;
    fireEvent.scroll(el);
    // A thumbnail loaded and made the content taller.
    geometry(el, 1200, 300);
    notify();
    expect(el.scrollTop).toBe(1200);
    // Scrolled up: growth leaves the view alone.
    el.scrollTop = 100;
    fireEvent.scroll(el);
    geometry(el, 1400, 300);
    notify();
    expect(el.scrollTop).toBe(100);
  } finally {
    vi.unstubAllGlobals();
  }
});

test("stopsFollowingWhenScrolledUp", () => {
  const { rerender } = render(<T items={[first]} sessionState="running" sessionId="s1" />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  el.scrollTop = 100;
  fireEvent.scroll(el);
  rerender(<T items={[first, second]} sessionState="running" sessionId="s1" />);
  expect(el.scrollTop).toBe(100);
  // Back at the bottom: following resumes.
  el.scrollTop = 700;
  fireEvent.scroll(el);
  rerender(
    <T
      items={[first, second, { kind: "text", key: "c", seq: 3, text: "c" }]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(el.scrollTop).toBe(1000);
});

test("jumpsToBottomAndFollowsAgainWhenJumpSignalChanges", () => {
  const { rerender } = render(<T items={[first]} sessionState="running" sessionId="s1" />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  el.scrollTop = 100;
  fireEvent.scroll(el);
  rerender(<T items={[first]} sessionState="running" sessionId="s1" jumpSignal={1} />);
  expect(el.scrollTop).toBe(1000);
  // Following again: a new item keeps the bottom.
  rerender(<T items={[first, second]} sessionState="running" sessionId="s1" jumpSignal={1} />);
  expect(el.scrollTop).toBe(1000);
});

test("staysPutWhenJumpSignalIsUnchanged", () => {
  const { rerender } = render(<T items={[first]} sessionState="running" sessionId="s1" />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  el.scrollTop = 100;
  fireEvent.scroll(el);
  // A message from another client arrives: no jump.
  rerender(<T items={[first, second]} sessionState="running" sessionId="s1" />);
  expect(el.scrollTop).toBe(100);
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
  render(<T items={items} sessionState="running" sessionId="s1" />);
  expect(screen.getByText("first block")).toBeInTheDocument();
  expect(screen.getByText("second block")).toBeInTheDocument();
  expect(error).not.toHaveBeenCalled();
  error.mockRestore();
});

test("unchangedItemsAreNotRerendered", () => {
  const { rerender } = render(<T items={[first]} sessionState="running" sessionId="s1" />);
  const before = markdownRenders.count;
  // A rebuilt copy of the same item, plus a new one.
  rerender(<T items={[{ ...first }, second]} sessionState="running" sessionId="s1" />);
  expect(markdownRenders.count - before).toBe(1);
});

test("toolWithoutResultIsRunningOnlyWhileLive", () => {
  const open = { ...tool, result: undefined };
  const { rerender } = render(<T items={[open]} sessionState="running" sessionId="s1" />);
  expect(screen.getByText("running")).toBeInTheDocument();
  rerender(<T items={[open]} sessionState="failed" sessionId="s1" />);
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
    <T
      items={[{ ...card, pending: false, answer: { behavior: "deny", text: "no" } }]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(screen.getByText("denied: no")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Allow" })).not.toBeInTheDocument();
});

test("answeredQuestionIsLabeledAnsweredNotAllowed", () => {
  render(
    <T
      items={[
        {
          kind: "card",
          key: "card-r2",
          seq: 1,
          requestId: "r2",
          toolName: "AskUserQuestion",
          input: {},
          pending: false,
          answer: { behavior: "allow", text: "Blue" },
        },
      ]}
      sessionState="running"
      sessionId="s1"
    />,
  );
  expect(screen.getByText("Blue")).toBeInTheDocument();
  expect(screen.queryByText(/allowed/)).not.toBeInTheDocument();
});

function answeredQuestion(input: unknown, text: string): Extract<TimelineItem, { kind: "card" }> {
  return {
    kind: "card",
    key: "card-q",
    seq: 1,
    at: "2026-12-17T10:00:00Z",
    requestId: "q",
    toolName: "AskUserQuestion",
    input,
    pending: false,
    answer: { behavior: "allow", text },
  };
}

test("answeredQuestionReadsLikeAnOwnerMessageWithItsHeader", () => {
  render(
    <T
      items={[
        answeredQuestion(
          {
            questions: [
              { header: "Color", question: "Which color?", options: [{ label: "Blue" }] },
              { header: "Size", question: "Which size?", options: [{ label: "L" }] },
            ],
          },
          "Blue, something I typed",
        ),
      ]}
    />,
  );
  const answer = screen.getByText("Blue, something I typed");
  const bubble = answer.closest("[data-answer]");
  expect(bubble).not.toBeNull();
  expect(bubble).toHaveClass(/owner/);
  expect(screen.getByText("Color · Size")).toBeInTheDocument();
  expect(bubble!.querySelector("time")).not.toBeNull();
  expect(screen.queryByText("AskUserQuestion")).not.toBeInTheDocument();
});

test("answeredQuestionFallsBackToTheQuestionWithoutHeader", () => {
  render(<T items={[answeredQuestion({ questions: [{ question: "Which color?" }] }, "Red")]} />);
  expect(screen.getByText("Which color?")).toBeInTheDocument();
  expect(screen.getByText("Red").closest("[data-answer]")).not.toBeNull();
});

test("answeredQuestionWithUnreadableInputShowsOnlyTheAnswer", () => {
  render(<T items={[answeredQuestion({}, "Red")]} />);
  const bubble = screen.getByText("Red").closest("[data-answer]");
  expect(bubble).not.toBeNull();
  expect(bubble!.querySelector("[data-answer-header]")).toBeNull();
});

test("deniedOrVoidQuestionStaysOneQuietLine", () => {
  render(
    <T
      items={[
        { ...answeredQuestion({}, "no"), answer: { behavior: "deny", text: "no" } },
        { ...answeredQuestion({}, ""), key: "card-v", answer: undefined },
      ]}
    />,
  );
  expect(screen.getByText("denied: no")).toBeInTheDocument();
  expect(screen.getByText("void")).toBeInTheDocument();
  expect(document.querySelector("[data-answer]")).toBeNull();
});

test("showsLoadingBeforeFirstPage", () => {
  render(<T items={[first]} loaded={false} />);
  expect(screen.getByText("Loading conversation…")).toBeInTheDocument();
  expect(screen.queryByText("a")).not.toBeInTheDocument();
  expect(screen.getByTestId("timeline")).toBeInTheDocument();
  expect(screen.getByLabelText("Loading")).toBeInTheDocument();
});

test("aFailedFirstPageSaysSoInsteadOfLoading", () => {
  render(<T items={[]} loaded={false} failed />);
  expect(screen.getByRole("alert")).toHaveTextContent("Could not load the conversation.");
  expect(screen.queryByText("Loading conversation…")).toBeNull();
  expect(screen.queryByLabelText("Loading")).toBeNull();
});

test("showsLoadingEarlier", () => {
  render(<T items={[first]} hasOlder loadingOlder />);
  const line = screen.getByText("Loading earlier…");
  expect(
    line.compareDocumentPosition(screen.getByText("a")) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});

test("requestsOlderWhileNearTop", () => {
  const onNeedOlder = vi.fn();
  const { rerender } = render(<T items={[first]} hasOlder onNeedOlder={onNeedOlder} />);
  const el = screen.getByTestId("timeline");
  geometry(el, 2000, 500);
  onNeedOlder.mockClear();
  el.scrollTop = 250;
  fireEvent.scroll(el);
  expect(onNeedOlder).toHaveBeenCalledTimes(1);
  onNeedOlder.mockClear();
  el.scrollTop = 301;
  fireEvent.scroll(el);
  expect(onNeedOlder).not.toHaveBeenCalled();
  rerender(<T items={[first]} hasOlder loadingOlder onNeedOlder={onNeedOlder} />);
  el.scrollTop = 0;
  fireEvent.scroll(el);
  expect(onNeedOlder).not.toHaveBeenCalled();
});

test("requestsOlderWhenViewNotFilled", () => {
  const onNeedOlder = vi.fn();
  render(<T items={[first]} hasOlder onNeedOlder={onNeedOlder} />);
  expect(onNeedOlder).toHaveBeenCalled();
});

test("keepsPositionWhenPrepending", () => {
  const older: TimelineItem[] = [
    { kind: "text", key: "x", seq: -2, text: "x" },
    { kind: "text", key: "y", seq: -1, text: "y" },
  ];
  const { rerender } = render(<T items={[first, second]} />);
  const el = screen.getByTestId("timeline");
  geometry(el, 2000, 500);
  el.scrollTop = 800;
  fireEvent.scroll(el);
  geometry(el, 2600, 500);
  rerender(<T items={[...older, first, second]} />);
  expect(el.scrollTop).toBe(1400);
});

test("followsBottomOnAppend", () => {
  const { rerender } = render(<T items={[first]} />);
  const el = screen.getByTestId("timeline");
  geometry(el, 1000, 300);
  el.scrollTop = 700;
  fireEvent.scroll(el);
  geometry(el, 1200, 300);
  rerender(<T items={[first, second]} />);
  expect(el.scrollTop).toBe(1200);
});

test("keepsPositionWhenLoadingLineToggles", () => {
  const { rerender } = render(<T items={[first, second]} hasOlder />);
  const el = screen.getByTestId("timeline");
  geometry(el, 2000, 500);
  el.scrollTop = 800;
  fireEvent.scroll(el);
  geometry(el, 2024, 500);
  rerender(<T items={[first, second]} hasOlder loadingOlder />);
  expect(el.scrollTop).toBe(824);
  geometry(el, 2000, 500);
  rerender(<T items={[first, second]} hasOlder />);
  expect(el.scrollTop).toBe(800);
});

test("skipsSubpixelRestoreWrites", () => {
  const older: TimelineItem[] = [{ kind: "text", key: "x", seq: -1, text: "x" }];
  const { rerender } = render(<T items={[first, second]} />);
  const el = screen.getByTestId("timeline");
  geometry(el, 2000, 500);
  el.scrollTop = 800;
  fireEvent.scroll(el);
  // The browser's scroll anchoring already moved the view to within a pixel of the target.
  let current = 1399.5;
  const write = vi.fn((v: number) => {
    current = v;
  });
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => current,
    set: write,
  });
  geometry(el, 2600, 500);
  rerender(<T items={[...older, first, second]} />);
  expect(write).not.toHaveBeenCalled();
  expect(el.scrollTop).toBe(1399.5);
});

test("openEditFormSurvivesTheMessageStoppingToBeEditable", async () => {
  const owner = (n: number): TimelineItem => ({
    kind: "owner",
    key: `owner-${n}`,
    seq: n,
    text: `message ${n}`,
    images: [],
  });
  const items = [owner(1), { kind: "text" as const, key: "a", seq: 2, text: "reply" }, owner(3)];
  const { rerender } = renderWithProviders(<T items={items} editableKey="owner-3" />);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  await userEvent.type(screen.getByRole("textbox", { name: "Edit message" }), " plus");
  // Another client sent: a newer message exists and nothing is editable now.
  rerender(<T items={[...items, owner(4)]} editableKey={undefined} />);
  expect(screen.getByRole("textbox", { name: "Edit message" })).toHaveValue("message 3 plus");
  expect(screen.getByRole("button", { name: "Resend" })).toBeDisabled();
  // Closing it drops the form for good.
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("textbox", { name: "Edit message" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
});
