import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { server } from "../../test/server";
import { followTerminal } from "./stream";

const frame = (event: string, data: unknown) =>
  `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`;
const output = (offset: number, text: string, old = false) =>
  frame("output", { offset, data: btoa(text), ...(old && { old }) });
const terminal = (state: string) => frame("terminal", { id: "t1", state });

// Each answer is one connection, which the server closes after it.
function serve(...answers: string[]) {
  const offsets: (string | null)[] = [];
  server.use(
    http.get("*/api/v1/terminals/t1/stream", ({ request }) => {
      offsets.push(new URL(request.url).searchParams.get("offset"));
      const body = answers.shift();
      return body === undefined
        ? HttpResponse.json({ title: "gone" }, { status: 404 })
        : new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
    }),
  );
  return offsets;
}

function record() {
  const log: string[] = [];
  return {
    log,
    handlers: {
      output: (data: Uint8Array, old: boolean) =>
        void log.push(`${old ? "old " : ""}${new TextDecoder().decode(data)}`),
      reset: () => void log.push("reset"),
      terminal: (t: { state: string }) => void log.push(t.state),
      connected: (connected: boolean) => void log.push(connected ? "connected" : "disconnected"),
      failed: (message: string) => void log.push(message),
    },
  };
}

test("aLostConnectionGoesOnFromTheLastByte", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, advanceTimeDelta: 200 });
  try {
    const offsets = serve(
      terminal("running") + output(0, "one", true),
      output(3, "two") + terminal("ended"),
    );
    const { log, handlers } = record();
    await followTerminal("t1", handlers, new AbortController().signal);
    expect(offsets).toEqual(["0", "3"]);
    expect(log).toEqual([
      "connected",
      "running",
      "old one",
      "disconnected",
      "connected",
      "two",
      "ended",
      "disconnected",
    ]);
  } finally {
    vi.useRealTimers();
  }
});

test("aGapInTheOutputClearsTheScreen", async () => {
  serve(output(0, "one") + output(900, "later") + terminal("ended"));
  const { log, handlers } = record();
  await followTerminal("t1", handlers, new AbortController().signal);
  expect(log).toEqual(["connected", "one", "reset", "later", "ended", "disconnected"]);
});

test("aTerminalThatIsGoneIsNotTriedAgain", async () => {
  const offsets = serve();
  const { log, handlers } = record();
  await followTerminal("t1", handlers, new AbortController().signal);
  expect(offsets).toHaveLength(1);
  expect(log).toEqual(["disconnected", "This terminal is gone"]);
});
