import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError, authEvents, expectData } from "../../api/client";
import type { AgentEvent, AgentSession } from "../../api/types";
import { basePath } from "../../lib/base";
import { getPreferences, usePreferences } from "../../lib/preferences";
import { initialSSEState, parseSSE } from "./sse";

const pageSize = 200;
const failurePauseMs = 2000;
const minBackoffMs = 1000;
const maxBackoffMs = 10_000;

function mergeEvents(current: AgentEvent[], incoming: AgentEvent[]): AgentEvent[] {
  const known = new Set(current.map((event) => event.seq));
  const fresh = incoming.filter((event) => !known.has(event.seq));
  if (fresh.length === 0) return current;
  return [...current, ...fresh].sort((a, b) => a.seq - b.seq);
}

function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        resolve();
      },
      { once: true },
    );
  });
}

// Loads the newest page of stored events, then follows the live stream.
// Older pages come on demand through loadOlder. Reconnects with a backoff from
// the last seq seen, so a dropped connection loses nothing.
export function useAgentStream(sessionId: string): {
  events: AgentEvent[];
  session: AgentSession | undefined;
  connected: boolean;
  loaded: boolean;
  hasOlder: boolean;
  loadingOlder: boolean;
  loadOlder: () => void;
} {
  const [events, setEvents] = useState<AgentEvent[]>([]);
  const [session, setSession] = useState<AgentSession | undefined>(undefined);
  const [connected, setConnected] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [hasOlder, setHasOlder] = useState(false);
  const [loadingOlder, setLoadingOlder] = useState(false);
  // loadOlder must stay stable and safe to call from effects, so it reads
  // these refs instead of state.
  // Kept where events are written, not in an effect: a child's layout effect
  // runs before this component's passive effects and calls loadOlder.
  const oldestRef = useRef<number | undefined>(undefined);
  const signalRef = useRef<AbortSignal | undefined>(undefined);
  const hasOlderRef = useRef(false);
  const loadingOlderRef = useRef(false);
  const [prevSessionId, setPrevSessionId] = useState(sessionId);
  // Reset during render, not in the effect, so no frame ever shows another
  // session's events (their seqs would collide in the merge).
  if (prevSessionId !== sessionId) {
    setPrevSessionId(sessionId);
    setEvents([]);
    setSession(undefined);
    setConnected(false);
    setLoaded(false);
    setHasOlder(false);
    setLoadingOlder(false);
  }
  // A new token restarts the stream after a 401 stopped it.
  const { token: currentToken } = usePreferences();

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let lastSeq = 0;
    signalRef.current = signal;
    hasOlderRef.current = false;
    loadingOlderRef.current = false;
    oldestRef.current = undefined;

    // Every write goes through these guards: a response of the previous
    // session can resolve after the render-time reset and before the cleanup
    // aborts it, and must not land in the new session's state.
    const add = (incoming: AgentEvent[]) => {
      if (signal.aborted) return;
      for (const event of incoming) {
        lastSeq = Math.max(lastSeq, event.seq);
        oldestRef.current = Math.min(oldestRef.current ?? event.seq, event.seq);
      }
      setEvents((current) => mergeEvents(current, incoming));
    };

    async function loadNewest() {
      // A token change re-runs this effect without the render-time reset.
      setHasOlder(false);
      setLoadingOlder(false);
      const page =
        expectData(
          await api.GET("/api/v1/agent-sessions/{sid}/events", {
            params: { path: { sid: sessionId }, query: { latest: true, limit: pageSize } },
            signal,
          }),
        ).events ?? [];
      if (signal.aborted) return;
      add(page);
      hasOlderRef.current = page.length === pageSize;
      setHasOlder(hasOlderRef.current);
      setLoaded(true);
    }

    async function readStream(onOpen: () => void) {
      const { actor, token } = getPreferences();
      const url = new URL(
        `${basePath}api/v1/agent-sessions/${encodeURIComponent(sessionId)}/stream`,
        window.location.href,
      );
      url.searchParams.set("after", String(lastSeq));
      const headers: Record<string, string> = { "X-Fuda-Actor": actor };
      if (token) headers.Authorization = `Bearer ${token}`;
      const response = await fetch(url, { headers, signal });
      if (response.status === 401) authEvents.dispatchEvent(new Event("authRequired"));
      if (!response.ok || response.body === null) {
        throw new ApiError(response.status, `HTTP ${response.status}`);
      }
      if (signal.aborted) return;
      setConnected(true);
      onOpen();
      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let state = initialSSEState;
      for (;;) {
        const { done, value } = await reader.read();
        if (done) return;
        const parsed = parseSSE(decoder.decode(value, { stream: true }), state);
        state = parsed.state;
        for (const frame of parsed.frames) {
          try {
            if (frame.event === "events") add(JSON.parse(frame.data) as AgentEvent[]);
            else if (frame.event === "session" && !signal.aborted) {
              setSession(JSON.parse(frame.data) as AgentSession);
            }
          } catch {
            // A malformed frame is skipped; the next reconnect refills from lastSeq.
          }
        }
      }
    }

    async function run() {
      let backoff = minBackoffMs;
      let firstPageLoaded = false;
      while (!signal.aborted) {
        try {
          if (!firstPageLoaded) {
            await loadNewest();
            firstPageLoaded = true;
          }
          // An open stream means the server is back; start over small.
          await readStream(() => {
            backoff = minBackoffMs;
          });
        } catch (error) {
          // The session is gone, or the token is wrong (the prompt was already
          // asked via authRequired; a new token re-runs this effect).
          if (error instanceof ApiError && (error.status === 404 || error.status === 401)) {
            setConnected(false);
            return;
          }
          // Otherwise aborted or unreachable; fall through to the retry.
        }
        if (signal.aborted) return;
        setConnected(false);
        await sleep(backoff, signal);
        backoff = Math.min(backoff * 2, maxBackoffMs);
      }
    }

    void run();
    return () => controller.abort();
  }, [sessionId, currentToken]);

  const loadOlder = useCallback(() => {
    const signal = signalRef.current;
    const oldest = oldestRef.current;
    if (!signal || signal.aborted || loadingOlderRef.current || !hasOlderRef.current) return;
    if (oldest === undefined) return;
    loadingOlderRef.current = true;
    setLoadingOlder(true);
    void (async () => {
      try {
        const page =
          expectData(
            await api.GET("/api/v1/agent-sessions/{sid}/events", {
              params: {
                path: { sid: sessionId },
                query: { latest: true, before: oldest, limit: pageSize },
              },
              signal,
            }),
          ).events ?? [];
        if (signal.aborted) return;
        for (const event of page) {
          oldestRef.current = Math.min(oldestRef.current ?? event.seq, event.seq);
        }
        setEvents((current) => mergeEvents(current, page));
        hasOlderRef.current = page.length === pageSize;
        setHasOlder(hasOlderRef.current);
      } catch {
        // hasOlder stays true, so a later call retries. Holding loadingOlder
        // for a pause keeps callers that re-run on !loadingOlder from looping.
        await sleep(failurePauseMs, signal);
      } finally {
        // A newer session owns the flags once the signal is replaced.
        if (signalRef.current === signal) {
          loadingOlderRef.current = false;
          setLoadingOlder(false);
        }
      }
    })();
  }, [sessionId]);

  return { events, session, connected, loaded, hasOlder, loadingOlder, loadOlder };
}
