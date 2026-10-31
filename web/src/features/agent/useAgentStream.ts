import { useEffect, useState } from "react";
import { api, authEvents, expectData } from "../../api/client";
import type { AgentEvent, AgentSession } from "../../api/types";
import { basePath } from "../../lib/base";
import { getPreferences } from "../../lib/preferences";
import { initialSSEState, parseSSE } from "./sse";

const pageSize = 500;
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

// Loads the stored events, then follows the live stream. Reconnects with a
// backoff from the last seq seen, so a dropped connection loses nothing.
// State is not reset when sessionId changes: render the caller with
// key={sessionId} to start another session clean.
export function useAgentStream(sessionId: string): {
  events: AgentEvent[];
  session: AgentSession | undefined;
  connected: boolean;
} {
  const [events, setEvents] = useState<AgentEvent[]>([]);
  const [session, setSession] = useState<AgentSession | undefined>(undefined);
  const [connected, setConnected] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let lastSeq = 0;

    const add = (incoming: AgentEvent[]) => {
      for (const event of incoming) lastSeq = Math.max(lastSeq, event.seq);
      setEvents((current) => mergeEvents(current, incoming));
    };

    async function loadStored() {
      for (;;) {
        const page =
          expectData(
            await api.GET("/api/v1/agent-sessions/{sid}/events", {
              params: { path: { sid: sessionId }, query: { after: lastSeq, limit: pageSize } },
              signal,
            }),
          ).events ?? [];
        add(page);
        if (page.length < pageSize) return;
      }
    }

    async function readStream() {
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
      if (!response.ok || response.body === null) throw new Error(`HTTP ${response.status}`);
      setConnected(true);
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
            else if (frame.event === "session") setSession(JSON.parse(frame.data) as AgentSession);
          } catch {
            // A malformed frame is skipped; the next reconnect refills from lastSeq.
          }
        }
      }
    }

    async function run() {
      let backoff = minBackoffMs;
      let loaded = false;
      while (!signal.aborted) {
        try {
          if (!loaded) {
            await loadStored();
            loaded = true;
          }
          const seqBefore = lastSeq;
          await readStream();
          // Progress or a clean open means the server is back; start over small.
          if (lastSeq > seqBefore) backoff = minBackoffMs;
        } catch {
          // Aborted, or the server is unreachable; either way fall through.
        }
        if (signal.aborted) return;
        setConnected(false);
        await sleep(backoff, signal);
        backoff = Math.min(backoff * 2, maxBackoffMs);
      }
    }

    void run();
    return () => controller.abort();
  }, [sessionId]);

  return { events, session, connected };
}
