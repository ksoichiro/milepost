import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { ReplySuggestions } from "./ReplySuggestions";
import type { TimelineItem } from "./timeline";

afterEach(() => vi.restoreAllMocks());

function turn(seq: number, text: string): TimelineItem[] {
  return [
    { kind: "owner", key: "o", seq: seq - 2, text: "go", images: [] },
    { kind: "text", key: `t${seq}`, seq: seq - 1, text },
    { kind: "turn", key: `r${seq}`, seq, durationMs: 1 },
  ];
}

const one = "Which color?\n1. Red\n2. Blue\n";
const two = "Please choose.\nColor:\n1. Red\n2. Blue\n\nSize:\n1. Small\n2. Large\n";

function capture(status = 204, body?: object) {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async ({ request }) => {
      sent.push(await request.json());
      return status === 204
        ? new HttpResponse(null, { status })
        : HttpResponse.json(body, {
            status,
            headers: { "Content-Type": "application/problem+json" },
          });
    }),
  );
  return sent;
}

test("oneTopicSendsAtOnce", async () => {
  const sent = capture();
  renderWithProviders(<ReplySuggestions sessionId="s1" items={turn(5, one)} sessionState="idle" />);
  await userEvent.click(screen.getByRole("button", { name: "2. Blue" }));
  await waitFor(() => expect(sent).toEqual([{ text: "2. Blue" }]));
});

test("severalTopicsSendTogether", async () => {
  const sent = capture();
  renderWithProviders(<ReplySuggestions sessionId="s1" items={turn(5, two)} sessionState="idle" />);
  const send = screen.getByRole("button", { name: "Send" });
  expect(send).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "2. Blue" }));
  expect(send).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "1. Red" }));
  await userEvent.click(screen.getByRole("button", { name: "1. Red" }));
  expect(send).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "2. Large" }));
  expect(send).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "1. Red" }));
  expect(send).toBeEnabled();
  expect(sent).toEqual([]);
  await userEvent.click(send);
  await waitFor(() => expect(sent).toEqual([{ text: "Color: 1. Red\nSize: 2. Large" }]));
});

test("rendersNothingWhenNotWaiting", () => {
  const { container, rerender } = renderWithProviders(
    <ReplySuggestions sessionId="s1" items={turn(5, one)} sessionState="running" />,
  );
  expect(container).toBeEmptyDOMElement();
  rerender(
    <ReplySuggestions
      sessionId="s1"
      items={[...turn(5, one), { kind: "owner", key: "o2", seq: 6, text: "x", images: [] }]}
      sessionState="idle"
    />,
  );
  expect(screen.queryByRole("button", { name: "2. Blue" })).not.toBeInTheDocument();
});

test("rendersNothingWithPendingQuestion", () => {
  const items: TimelineItem[] = [
    ...turn(5, one).slice(0, 2),
    {
      kind: "card",
      key: "c",
      seq: 4,
      requestId: "r",
      toolName: "AskUserQuestion",
      input: {},
      pending: true,
    },
    ...turn(5, one).slice(2),
  ];
  renderWithProviders(<ReplySuggestions sessionId="s1" items={items} sessionState="idle" />);
  expect(screen.queryByRole("button", { name: "2. Blue" })).not.toBeInTheDocument();
});

test("disabledWhenOffline", () => {
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
  renderWithProviders(<ReplySuggestions sessionId="s1" items={turn(5, one)} sessionState="idle" />);
  expect(screen.getByRole("button", { name: "2. Blue" })).toBeDisabled();
});

test("selectionsResetOnNewTurn", async () => {
  const { rerender } = renderWithProviders(
    <ReplySuggestions sessionId="s1" items={turn(5, two)} sessionState="idle" />,
  );
  await userEvent.click(screen.getByRole("button", { name: "1. Red" }));
  expect(screen.getByRole("button", { name: "1. Red" })).toHaveAttribute("aria-pressed", "true");
  act(() => {
    rerender(<ReplySuggestions sessionId="s1" items={turn(9, two)} sessionState="idle" />);
  });
  expect(screen.getByRole("button", { name: "1. Red" })).toHaveAttribute("aria-pressed", "false");
});

test("failureShowsErrorAndKeepsChoices", async () => {
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  renderWithProviders(<ReplySuggestions sessionId="s1" items={turn(5, one)} sessionState="idle" />);
  await userEvent.click(screen.getByRole("button", { name: "2. Blue" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("The agent is not reachable");
  expect(screen.getByRole("button", { name: "1. Red" })).toBeEnabled();
  expect(screen.getByRole("button", { name: "2. Blue" })).toBeEnabled();
});

test("buttonsDisabledWhilePendingAndAfterSend", async () => {
  const sent: unknown[] = [];
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => (release = resolve));
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async ({ request }) => {
      sent.push(await request.json());
      await gate;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<ReplySuggestions sessionId="s1" items={turn(5, one)} sessionState="idle" />);
  await userEvent.click(screen.getByRole("button", { name: "2. Blue" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "1. Red" })).toBeDisabled());
  release();
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.getByRole("button", { name: "1. Red" })).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "1. Red" }));
  expect(sent).toEqual([{ text: "2. Blue" }]);
});

test("errorClearsOnNewTurn", async () => {
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  const { rerender } = renderWithProviders(
    <ReplySuggestions sessionId="s1" items={turn(5, one)} sessionState="idle" />,
  );
  await userEvent.click(screen.getByRole("button", { name: "2. Blue" }));
  expect(await screen.findByRole("alert")).toBeInTheDocument();
  rerender(<ReplySuggestions sessionId="s1" items={turn(9, one)} sessionState="idle" />);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("severalTopicPicksSurviveFailure", async () => {
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  renderWithProviders(<ReplySuggestions sessionId="s1" items={turn(5, two)} sessionState="idle" />);
  await userEvent.click(screen.getByRole("button", { name: "1. Red" }));
  await userEvent.click(screen.getByRole("button", { name: "2. Large" }));
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByRole("alert")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "1. Red" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByRole("button", { name: "2. Large" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
});
