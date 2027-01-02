import { ApiError, authEvents } from "../../api/client";
import type { Terminal } from "../../api/types";
import { basePath } from "../../lib/base";
import { getPreferences } from "../../lib/preferences";
import { initialSSEState, parseSSE } from "../agent/sse";
import { fromBase64 } from "./input";

const minBackoffMs = 1000;
const maxBackoffMs = 10_000;

export type TerminalHandlers = {
  // old: printed before this browser asked, so programs got their answers then.
  output(data: Uint8Array, old: boolean): void;
  // Output in between is gone: what is on the screen does not go on from here.
  reset(): void;
  terminal(terminal: Terminal): void;
  connected(connected: boolean): void;
  // It will not come back by itself.
  failed(message: string): void;
};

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

// Follows a terminal until it ends or signal is aborted, and connects again
// from the last byte it has.
export async function followTerminal(
  id: string,
  on: TerminalHandlers,
  signal: AbortSignal,
): Promise<void> {
  let offset = 0;
  let ended = false;

  function take(event: string, data: string) {
    if (signal.aborted) return;
    if (event === "terminal") {
      const terminal = JSON.parse(data) as Terminal;
      ended = terminal.state === "ended";
      on.terminal(terminal);
    } else if (event === "output") {
      const frame = JSON.parse(data) as { offset: number; data: string; old?: boolean };
      const bytes = fromBase64(frame.data);
      if (frame.offset !== offset) on.reset();
      offset = frame.offset + bytes.length;
      on.output(bytes, frame.old === true);
    }
  }

  async function read(opened: () => void) {
    const { actor, token } = getPreferences();
    const url = new URL(
      `${basePath}api/v1/terminals/${encodeURIComponent(id)}/stream`,
      window.location.href,
    );
    url.searchParams.set("offset", String(offset));
    const headers: Record<string, string> = { "X-Milepost-Actor": actor };
    if (token) headers.Authorization = `Bearer ${token}`;
    const response = await fetch(url, { headers, signal, cache: "no-store" });
    if (response.status === 401) authEvents.dispatchEvent(new Event("authRequired"));
    if (!response.ok || response.body === null) {
      throw new ApiError(response.status, `HTTP ${response.status}`);
    }
    if (signal.aborted) return;
    opened();
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let state = initialSSEState;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      const parsed = parseSSE(decoder.decode(value, { stream: true }), state);
      state = parsed.state;
      for (const frame of parsed.frames) take(frame.event, frame.data);
    }
  }

  let backoff = minBackoffMs;
  while (!signal.aborted) {
    try {
      await read(() => {
        backoff = minBackoffMs;
        on.connected(true);
      });
    } catch (error) {
      if (signal.aborted) return;
      if (error instanceof ApiError && [401, 403, 404].includes(error.status)) {
        on.connected(false);
        on.failed(
          error.status === 404
            ? "This terminal is gone"
            : "The server did not accept the token of this browser",
        );
        return;
      }
      // Otherwise unreachable: try again.
    }
    if (signal.aborted) return;
    on.connected(false);
    if (ended) return;
    await sleep(backoff, signal);
    backoff = Math.min(backoff * 2, maxBackoffMs);
  }
}
