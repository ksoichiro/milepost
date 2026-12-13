import type { QueryClient } from "@tanstack/react-query";
import { ApiError, api, expectData } from "../api/client";
import { queryKeys } from "../api/queries";
import type { Task } from "../api/types";
import { getPreferences } from "../lib/preferences";
import { alreadyApplied } from "./diff";
import { getEntries, loadQueue, removeEntry, updateEntry } from "./queue";
import type { Entry } from "./types";

// The server words a failed compare-and-set as "task X was modified at T"
// (store.updateTaskTx; a server test pins it). 409 alone is not enough: closing
// a task under a running agent turn is a 409 too.
export function isStaleConflict(error: unknown): boolean {
  return (
    error instanceof ApiError && error.status === 409 && error.detail.includes("was modified at")
  );
}

// The request may not have reached the server, or the server cannot take it
// now. The entry stays and the flush stops.
function isUnreachable(error: unknown): boolean {
  return error instanceof TypeError || (error instanceof ApiError && error.status >= 500);
}

// Device and server clocks differ a little, and a live send that lost its
// answer happened just before the entry was queued. A lookup for an entry that
// may have been sent accepts anything created this long before it was queued.
const clockSkewMs = 60_000;

// The service worker answers a read from its cache when the network fails. The
// lookups below decide whether to send again or to drop an entry, so a cached
// answer is no answer: treat it like an unreachable server.
function fresh<T extends { response: Response }>(result: T): T {
  if (result.response.headers.get("X-Milepost-Cached") !== null) {
    throw new TypeError("answered from the cache");
  }
  return result;
}

function taskKey(entry: Entry): string | null {
  return entry.kind === "create" ? null : entry.taskId.toUpperCase();
}

async function send(entry: Entry): Promise<Task | null> {
  switch (entry.kind) {
    case "update":
      return expectData(
        await api.PATCH("/api/v1/tasks/{id}", {
          params: { path: { id: entry.taskId } },
          body: {
            ...entry.patch,
            ...(entry.baseUpdatedAt !== null && { expected_updated_at: entry.baseUpdatedAt }),
          },
        }),
      );
    case "move":
      return expectData(
        await api.POST("/api/v1/tasks/{id}/move", {
          params: { path: { id: entry.taskId } },
          body: entry.move,
        }),
      );
    case "create":
      return expectData(
        await api.POST("/api/v1/projects/{prefix}/tasks", {
          params: { path: { prefix: entry.prefix } },
          body: entry.input,
        }),
      );
    case "comment":
      await api.POST("/api/v1/tasks/{id}/comments", {
        params: { path: { id: entry.taskId } },
        body: { body: entry.body },
      });
      return null;
  }
}

// Whether an entry that failed at the network level did reach the server.
async function wasSent(entry: Entry): Promise<boolean> {
  const since = Date.parse(entry.queuedAt) - clockSkewMs;
  if (entry.kind === "comment") {
    const detail = expectData(
      fresh(await api.GET("/api/v1/tasks/{id}", { params: { path: { id: entry.taskId } } })),
    );
    const { actor } = getPreferences();
    return (detail.comments ?? []).some(
      (comment) =>
        comment.actor === actor &&
        comment.body.trim() === entry.body.trim() &&
        Date.parse(comment.created_at) >= since,
    );
  }
  if (entry.kind === "create") {
    const page = expectData(
      fresh(
        await api.GET("/api/v1/tasks", {
          params: { query: { q: `project:${entry.prefix} open:all`, sort: "created", limit: 50 } },
        }),
      ),
    );
    return (page.items ?? []).some(
      (task) => task.title === entry.input.title.trim() && Date.parse(task.created_at) >= since,
    );
  }
  return false;
}

export type FlushOutcome = { sent: number; waiting: number; stopped: boolean };

let running = false;

async function run(qc: QueryClient): Promise<FlushOutcome> {
  await loadQueue();
  const blocked = new Set<string>();
  const touched = new Set<string>();
  const prefixes = new Set<string>();
  let sent = 0;
  let stopped = false;

  // An entry's task is blocked while an earlier entry for it waits for the
  // owner, because the later edits were made on top of the earlier one.
  const finish = async (entry: Entry, result: Task | null) => {
    sent += 1;
    prefixes.add(entry.prefix);
    const key = taskKey(entry);
    if (entry.kind !== "create") touched.add(entry.taskId);
    await removeEntry(entry.seq);
    // The next edit of the same task is compared against what this write left.
    if (result !== null && key !== null) {
      for (const later of getEntries()) {
        if (later.kind === "update" && later.seq > entry.seq && taskKey(later) === key) {
          await updateEntry(later.seq, { baseUpdatedAt: result.updated_at });
        }
      }
    }
  };

  for (const queued of [...getEntries()]) {
    if (stopped) break;
    const entry = getEntries().find((e) => e.seq === queued.seq);
    if (entry === undefined) continue;
    const key = taskKey(entry);
    if (entry.state !== "pending") {
      if (key !== null) blocked.add(key);
      continue;
    }
    if (key !== null && blocked.has(key)) continue;

    // Only the answer to the write itself says whether it landed. A failed
    // lookup or a surprise elsewhere says nothing, so maybeSent stays then.
    let posting = false;
    try {
      if (entry.maybeSent && (await wasSent(entry))) {
        await finish(entry, null);
        continue;
      }
      // Recorded before the request: if the page dies mid-flight, the next
      // flush looks for the entry on the server instead of sending it twice.
      const risky = entry.kind === "create" || entry.kind === "comment";
      if (risky && !entry.maybeSent) await updateEntry(entry.seq, { maybeSent: true });
      posting = true;
      await finish(entry, await send(entry));
    } catch (error) {
      const refused = posting && error instanceof ApiError && error.status < 500;
      if (isUnreachable(error)) {
        stopped = true;
      } else if (error instanceof ApiError && error.status === 401) {
        if (refused) await updateEntry(entry.seq, { maybeSent: false });
        stopped = true;
      } else if (isStaleConflict(error) && entry.kind === "update") {
        try {
          const server = expectData(
            fresh(await api.GET("/api/v1/tasks/{id}", { params: { path: { id: entry.taskId } } })),
          );
          if (alreadyApplied(entry.patch, server)) {
            await finish(entry, server);
            continue;
          }
        } catch (lookup) {
          if (isUnreachable(lookup)) {
            stopped = true;
            continue;
          }
        }
        await updateEntry(entry.seq, {
          state: "conflict",
          error: error instanceof ApiError ? error.detail : "conflict",
        });
        if (key !== null) blocked.add(key);
      } else {
        await updateEntry(entry.seq, {
          ...(refused && { maybeSent: false }),
          state: "failed",
          error: error instanceof Error ? error.message : "Request failed",
        });
        if (key !== null) blocked.add(key);
      }
    }
  }

  if (sent > 0) {
    for (const prefix of prefixes) {
      void qc.invalidateQueries({ queryKey: queryKeys.tasksPrefix(prefix) });
    }
    for (const id of touched) void qc.invalidateQueries({ queryKey: queryKeys.task(id) });
    void qc.invalidateQueries({ queryKey: queryKeys.projects });
  }
  return { sent, waiting: getEntries().length, stopped };
}

// Sends the queued writes in order. Safe to call from anywhere and as often as
// wanted: a second call while one runs, or while another tab runs one, does
// nothing.
export async function flushQueue(qc: QueryClient): Promise<FlushOutcome | undefined> {
  if (running) return undefined;
  running = true;
  try {
    const locks = typeof navigator === "undefined" ? undefined : navigator.locks;
    if (locks === undefined) return await run(qc);
    return await locks.request("milepost-offline-flush", { ifAvailable: true }, async (lock) =>
      lock === null ? undefined : run(qc),
    );
  } finally {
    running = false;
  }
}
