import { act, render, renderHook, waitFor } from "@testing-library/react";
import { useLayoutEffect } from "react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AgentEvent, AgentSession } from "../../api/types";
import { authEvents } from "../../api/client";
import { setPreferences } from "../../lib/preferences";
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
    project_id: "p1",
    help: false,
    backend: "claude",
    kind: "task",
    title: "",
    done: false,
    state,
    state_detail: "",
    attention: "",
    actor: "claude-code",
    base_commit: "",
    branch: "b",
    conversation_id: "",
    created_at: "2026-10-31T00:00:00Z",
    updated_at: "2026-10-31T00:00:00Z",
    effort: "",
    finished_at: null,
    host_pid: 0,
    host_seen_at: null,
    model: "",
    permission_mode: "",
    preview_url: null,
    resume_at: null,
    subject_task_id: null,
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

  it("reportsAFirstPageThatIsGone", async () => {
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", () => new HttpResponse(null, { status: 404 })),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });

    expect(result.current.failed).toBe(false);
    await waitFor(() => expect(result.current.failed).toBe(true));
    expect(result.current.loaded).toBe(false);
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
        if (before === null) return HttpResponse.json({ events: range(401, 600) });
        if (before === "401") return HttpResponse.json({ events: range(201, 400) });
        return HttpResponse.json({ events: range(151, 200) });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    expect(result.current.hasOlder).toBe(true);

    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.events).toHaveLength(400));
    expect(result.current.events.map((e) => e.seq)).toEqual(range(201, 600).map((e) => e.seq));
    await waitFor(() => expect(result.current.loadingOlder).toBe(false));
    expect(result.current.hasOlder).toBe(true);

    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.hasOlder).toBe(false));
    expect(befores).toEqual([null, "401", "201"]);
    expect(result.current.events).toHaveLength(450);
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
    let olderRequested = false;
    let streamRequests = 0;
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", async ({ request }) => {
        if (new URL(request.url).searchParams.get("before") === null) {
          return HttpResponse.json({ events: range(201, 400) });
        }
        olderRequested = true;
        await olderHeld;
        return HttpResponse.json({ events: range(1, 200) });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => {
        streamRequests += 1;
        // Open the stream only once the older page is in flight.
        if (streamRequests > 1) return new Promise<Response>(() => {});
        return (async () => {
          while (!olderRequested) await new Promise((resolve) => setTimeout(resolve, 10));
          return sseResponse(`event: events\ndata: ${JSON.stringify([event(401)])}\n\n`);
        })();
      }),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.events.map((e) => e.seq)).toContain(401));
    expect(result.current.loadingOlder).toBe(true);
    releaseOlder();

    await waitFor(() => expect(result.current.events).toHaveLength(401));
    expect(result.current.events.map((e) => e.seq)).toEqual(range(1, 401).map((e) => e.seq));
  });

  it("loadOlderFromChildLayoutEffectUsesFirstPageOldest", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    const befores: (string | null)[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        const before = new URL(request.url).searchParams.get("before");
        befores.push(before);
        return HttpResponse.json({ events: before === null ? range(201, 400) : [event(5)] });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );
    function Child(props: { ready: boolean; loadOlder: () => void }) {
      useLayoutEffect(() => {
        if (props.ready) props.loadOlder();
      }, [props]);
      return null;
    }
    function Host() {
      const stream = useAgentStream("s1");
      return <Child ready={stream.loaded && stream.hasOlder} loadOlder={stream.loadOlder} />;
    }
    render(<Host />, { wrapper: createWrapper() });

    await waitFor(() => expect(befores).toContain("201"));
  });

  it("failedOlderPagePausesThenRetries", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    const befores: (string | null)[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        const before = new URL(request.url).searchParams.get("before");
        befores.push(before);
        if (before === null) return HttpResponse.json({ events: range(201, 400) });
        if (befores.length === 2) return new HttpResponse(null, { status: 500 });
        return HttpResponse.json({ events: range(1, 200) });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    act(() => result.current.loadOlder());
    await waitFor(() => expect(befores).toHaveLength(2));
    await new Promise((resolve) => setTimeout(resolve, 1000));
    expect(result.current.loadingOlder).toBe(true);
    act(() => result.current.loadOlder());
    expect(befores).toHaveLength(2);

    await waitFor(() => expect(result.current.loadingOlder).toBe(false), { timeout: 3000 });
    expect(result.current.hasOlder).toBe(true);
    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.events).toHaveLength(400));
    expect(befores).toEqual([null, "201", "201"]);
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
  it("failedOlderPageSetsOlderFailedUntilNextCall", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    let failing = true;
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        if (new URL(request.url).searchParams.get("before") === null) {
          return HttpResponse.json({ events: range(201, 400) });
        }
        if (failing) return new HttpResponse(null, { status: 500 });
        return HttpResponse.json({ events: range(1, 200) });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", () => new Promise<Response>(() => {})),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    expect(result.current.olderFailed).toBe(false);
    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.olderFailed).toBe(true));
    await waitFor(() => expect(result.current.loadingOlder).toBe(false), { timeout: 3000 });
    // Stays failed after the pause, so a caller that retries on !loadingOlder stops.
    expect(result.current.olderFailed).toBe(true);

    failing = false;
    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.events).toHaveLength(400));
    expect(result.current.olderFailed).toBe(false);
  });

  it("tokenChangeKeepsLoadedPagesAndResumesFromLastSeq", async () => {
    const range = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => event(from + i));
    const befores: (string | null)[] = [];
    const afters: string[] = [];
    server.use(
      http.get("*/api/v1/agent-sessions/s1/events", ({ request }) => {
        const before = new URL(request.url).searchParams.get("before");
        befores.push(before);
        return HttpResponse.json({ events: before === null ? range(201, 400) : range(101, 200) });
      }),
      http.get("*/api/v1/agent-sessions/s1/stream", ({ request }) => {
        afters.push(new URL(request.url).searchParams.get("after") ?? "");
        return new Promise<Response>(() => {});
      }),
    );

    const { result } = renderHook(() => useAgentStream("s1"), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    act(() => result.current.loadOlder());
    await waitFor(() => expect(result.current.events).toHaveLength(300));
    expect(result.current.hasOlder).toBe(false);

    act(() => setPreferences({ token: "new-token" }));
    await waitFor(() => expect(afters).toHaveLength(2));
    // No refetch of the newest page, and the stream resumes after the last seq
    // held, so events missed meanwhile arrive in order.
    expect(befores).toEqual([null, "201"]);
    expect(afters[1]).toBe("400");
    expect(result.current.events).toHaveLength(300);
    expect(result.current.hasOlder).toBe(false);
  });
});
