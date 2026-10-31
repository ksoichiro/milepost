import { describe, expect, it } from "vitest";
import { initialSSEState, parseSSE } from "./sse";

describe("parseSSE", () => {
  it("parsesFramesAcrossChunks", () => {
    const first = parseSSE('event: events\ndata: [{"seq":1}', initialSSEState);
    expect(first.frames).toEqual([]);

    const second = parseSSE("]\n\nevent: session\ndata: {", first.state);
    expect(second.frames).toEqual([{ event: "events", data: '[{"seq":1}]' }]);

    const third = parseSSE('"id":"a"}\r\n\r\n', second.state);
    expect(third.frames).toEqual([{ event: "session", data: '{"id":"a"}' }]);
  });

  it("joinsMultipleDataLines", () => {
    const { frames } = parseSSE("event: x\ndata: a\ndata: b\n\n", initialSSEState);
    expect(frames).toEqual([{ event: "x", data: "a\nb" }]);
  });

  it("crlfSplitAcrossChunks", () => {
    const first = parseSSE("data: a\r", initialSSEState);
    expect(first.frames).toEqual([]);
    const second = parseSSE("\ndata: b\r\n\r\n", first.state);
    expect(second.frames).toEqual([{ event: "message", data: "a\nb" }]);
  });

  it("ignoresPingComments", () => {
    const { frames, state } = parseSSE(": ping\n\nevent: events\ndata: []\n\n", initialSSEState);
    expect(frames).toEqual([{ event: "events", data: "[]" }]);
    expect(state).toEqual(initialSSEState);
  });
});
