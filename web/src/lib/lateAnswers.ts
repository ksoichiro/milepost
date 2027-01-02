import type { QueryClient } from "@tanstack/react-query";

// Longer than a browser keeps a request waiting for its answer.
const keepRefetchesMs = 10 * 60_000;

// Refetches what is on screen when the network answer of a read arrives after
// the service worker already answered it from its cache (see pwa.ts). The
// refetch is as slow as the read it follows, so its own late answers come back
// here too. They must not refetch again: while the server stays slow, an idle
// page would never stop loading it. So the time span of each refetch is kept,
// and an answer to a request that started inside one is ignored.
export function createLateAnswerRefetch(client: QueryClient): (startedAt: number) => void {
  let refetches: { from: number; until: number }[] = [];
  return (startedAt) => {
    if (refetches.some(({ from, until }) => from <= startedAt && startedAt < until)) return;

    const now = Date.now();
    refetches = refetches.filter(({ until }) => until > now - keepRefetchesMs);
    const refetch = { from: now, until: Infinity };
    refetches.push(refetch);
    // A burst of late answers must not keep restarting the same fetches.
    const settled = client.invalidateQueries(undefined, { cancelRefetch: false });

    // The refetch started all its queries above. A later fetch is someone
    // else's (a screen was opened, a write, a poll) and the data its late
    // answer brings must reach the screen, so the span ends there.
    const end = () => {
      refetch.until = Math.min(refetch.until, Date.now());
      unsubscribe();
    };
    const unsubscribe = client.getQueryCache().subscribe((event) => {
      if (event.type === "updated" && event.action.type === "fetch") end();
    });
    void settled.then(end);
  };
}
