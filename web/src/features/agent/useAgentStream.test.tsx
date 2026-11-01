import { act, renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AgentEvent, AgentSession } from "../../api/types";
import { authEvents } from "../../api/client";
import { createWrapper } from "../../test/render";
import { server } from "../../test/server";
import { useAgentStream } from "./useAgentStream";

function event(seq: number): AgentEvent {
  return {
    seq,
    session_id: "s1",
    source: "claude",
    type: "assistant",
    payload: {},
    created_at: "2026-10-31T00:00:00Z",
  };
}

function session(state: string): AgentSession {
  return {
    id: "s1",
    task_id: "t1",
    state,
    state_detail: "",
    actor: "claude-code",
    base_commit: "",
    branch: "b",
    claude_session_id: "",
    created_at: "2026-10-31T00:00:00Z",
    updated_at: "2026-10-31T00:00:00Z",
    effort: "",
    finished_at: null,
    host_pid: 0,
    host_seen_at: null,
    model: "",
    permission_mode: "",
    preview_url: null,
    trigger: "manual",
    worktree_path: "/w",
  };
}

// A body that ends after the given frames, like a server that closed the stream.
function sseResponse(text: string): Response {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(encoder.encode(text));
      controller.close();
    },
  });
  return new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
}

describe("useAgentStream", () => {
  it("streamMergesWithoutDuplicates", async () => {
    const afters: string[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () =>
        HttpResponse.json({ events: [event(1), event(2)] }),
      ),
      http.get("*/api/v1/agent-sessions/s1/stream", ({ request }) => {
        afters.push(new URL(request.url).searchParams.get("after") ?? "");
        return sseResponse(
          `event: events\ndata: ${JSON.stringify([event(2), event(3)])}\n\n` +
            `: ping\n\n` +
            `event: session\ndata: ${JSON.stringify(session("running"))}\n\n`,
        );
      }),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });

    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([1, 2, 3]));
    await waitFor(() => expect(result.current.session?.state).toBe("running"));
    expect(afters[0]).toBe("2");
  });

  it("streamReconnectsFromLastSeq", async () => {
    const afters: string[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () =>
        HttpResponse.json({ events: [event(1)] }),
      ),
      http.get("*/api/v1/agent-sessions/s1/stream", ({ request }) => {
        const after = new URL(request.url).searchParams.get("after") ?? "";
        afters.push(after);
        return afters.length === 1
          ? sseResponse(`event: events\ndata: ${JSON.stringify([event(2)])}\n\n`)
          : sseResponse(`event: events\ndata: ${JSON.stringify([event(3)])}\n\n`);
      }),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });

    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([1, 2, 3]), {
      timeout: 4000,
    });
    expect(afters.slice(0, 2)).toEqual(["1", "2"]);
  });

  it("resetsWhenSessionChanges", async () => {
    server.use(
      http.get("*/api/v1/agent-sessions/:sid/events", ({ params }) =>
        HttpResponse.json({ events: params.sid === "s1" ? [event(1), event(2)] : [event(1)] }),
      ),
      http.get("*/api/v1/agent-sessions/:sid/stream", () => new Promise<Response>(() => {})),
    );

    const { result, rerender } = renderHook(({ id }) => useAgentStream(id), {
      wrapper: createWrapper(),
      initialProps: { id: "s1" },
    });
    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([1, 2]));

    rerender({ id: "s2" });

    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([1]));
    expect(result.current.session).toBeUndefined();
    expect(result.current.connected).toBe(false);
  });

  it("ignoresLateEventsFromPreviousSession", async () => {
    let releaseFirst: () => void = () => {};
    const firstHeld = new Promise<void>((resolve) => {
      releaseFirst = resolve;
    });
    server.use(
      http.get("*/api/v1/agent-sessions/:sid/events", async ({ params }) => {
        if (params.sid === "s1") {
          await firstHeld;
          return HttpResponse.json({ events: [event(7), event(8)] });
        }
        return HttpResponse.json({ events: [event(1)] });
      }),
      http.get("*/api/v1/agent-sessions/:sid/stream", () => new Promise<Response>(() => {})),
    );

    const { result, rerender } = renderHook(({ id }) => useAgentStream(id), {
      wrapper: createWrapper(),
      initialProps: { id: "s1" },
    });
    rerender({ id: "s2" });
    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([1]));

    releaseFirst();
    await new Promise((resolve) => setTimeout(resolve, 200));

    expect(result.current.events.map((e) => e.seq)).toEqual([1]);
  });

  it("stopsOn404", async () => {
    let streams = 0;
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () => HttpResponse.json({ events: [] })),
      http.get("*/api/v1/agent-sessions/s1/stream", () => {
        streams += 1;
        return new HttpResponse(null, { status: 404 });
      }),
    );

    renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });

    await waitFor(() => expect(streams).toBe(1));
    await new Promise((resolve) => setTimeout(resolve, 1500));
    expect(streams).toBe(1);
  });

  it("firesAuthRequiredOnceOn401", async () => {
    let streams = 0;
    let fired = 0;
    const onAuth = () => (fired += 1);
    authEvents.addEventListener("authRequired", onAuth);
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () => HttpResponse.json({ events: [] })),
      http.get("*/api/v1/agent-sessions/s1/stream", () => {
        streams += 1;
        return new HttpResponse(null, { status: 401 });
      }),
    );

    renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });

    await waitFor(() => expect(streams).toBe(1));
    await new Promise((resolve) => setTimeout(resolve, 1500));
    authEvents.removeEventListener("authRequired", onAuth);
    expect(streams).toBe(1);
    expect(fired).toBe(1);
  });

  it("firstPageIsTheNewest", async () => {
    const requests: URLSearchParams[] = [];
    const afters: string[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        requests.push(new URL(request.url).searchParams);
        return HttpResponse.json({ events: [event(9), event(10)] });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", ({ request }) => {
        afters.push(new URL(request.url).searchParams.get("after") ?? "");
        return new Promise<Response>(() => {});
      }),
    );

    renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });

    await waitFor(() => expect(afters).toEqual(["10"]));
    expect(requests[0]?.get("latest")).toBe("true");
    expect(requests[0]?.get("limit")).toBe("200");
    expect(requests[0]?.has("before")).toBe(false);
  });

  it("loadOlderFetchesBeforeOldest", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    const befores: (string | null)[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        const before = new URL(request.url).searchParams.get("before");
        befores.push(before);
        if (before === null) return HttpResponse.json({ events: range(201, 400) });
        if (before === "201") return HttpResponse.json({ events: range(1, 200) });
        return HttpResponse.json({ events: [] });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    expect(result.current.hasOlder).toBe(true);

    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.events).toHaveLength(400));
    expect(befores).toEqual([null, "201"]);
    expect(result.current.events.map((e) => e.seq)).toEqual(range(1, 400).map((e) => e.seq));
    await waitFor(() => expect(result.current.loadingOlder).toBe(false));
    expect(result.current.hasOlder).toBe(true);

    // A short page ends the history.
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () => HttpResponse.json({ events: [] })),
    );
    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.hasOlder).toBe(false));
  });

  it("shortFirstPageHasNoOlder", async () => {
    let requests = 0;
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () => {
        requests += 1;
        return HttpResponse.json({ events: [event(1), event(2), event(3)] });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    expect(result.current.hasOlder).toBe(false);

    act(() => result.current.loadOlder());
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(requests).toBe(1);
  });

  it("olderPageAndStreamMerge", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    let releaseOlder: () => void = () => {};
    const olderHeld = new Promise<void>((resolve) => {
      releaseOlder = resolve;
    });
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", async ({ request }) => {
        if (new URL(request.url).searchParams.get("before") === null) {
          return HttpResponse.json({ events: range(201, 400) });
        }
        await olderHeld;
        return HttpResponse.json({ events: range(1, 200) });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () =>
        sseResponse(`event: events\ndata: ${JSON.stringify([event(401)])}\n\n`),
      ),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.events).toHaveLength(201));
    act(() => result.current.loadOlder());
    releaseOlder();

    await waitFor(() => expect(result.current.events).toHaveLength(401));
    expect(result.current.events.map((e) => e.seq)).toEqual(range(1, 401).map((e) => e.seq));
  });

  it("olderPageOfPreviousSessionIsDropped", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    let releaseOlder: () => void = () => {};
    const olderHeld = new Promise<void>((resolve) => {
      releaseOlder = resolve;
    });
    server.use(
      http.get("*/api/v1/agent-sessions/:sid/events", async ({ params, request }) => {
        if (params.sid === "s2") return HttpResponse.json({ events: [event(500)] });
        if (new URL(request.url).searchParams.get("before") === null) {
          return HttpResponse.json({ events: range(201, 400) });
        }
        await olderHeld;
        return HttpResponse.json({ events: range(1, 200) });
      }),
      http.get("*/api/v1/agent-sessions/:sid/stream", () => new Promise<Response>(() => {})),
    );

    const { result, rerender } = renderHook(({ id }) => useAgentStream(id), {
      wrapper: createWrapper(),
      initialProps: { id: "s1" },
    });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    act(() => result.current.loadOlder());
    rerender({ id: "s2" });
    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toEqual([500]));

    releaseOlder();
    await new Promise((resolve) => setTimeout(resolve, 200));

    expect(result.current.events.map((e) => e.seq)).toEqual([500]);
    expect(result.current.loadingOlder).toBe(false);
  });
});
