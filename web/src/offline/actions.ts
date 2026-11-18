import type { QueryClient } from "@tanstack/react-query";
import { queryKeys } from "../api/queries";
import { removeEntry, updateEntry } from "./queue";
import { flushQueue } from "./replay";
import type { Entry, UpdateEntry } from "./types";

// A short line saying what an entry does, for the queue panel.
export function describeEntry(entry: Entry): string {
  switch (entry.kind) {
    case "update": {
      const fields = Object.keys(entry.patch)
        .filter((key) => key !== "stop_sessions")
        .map((key) => key.replace(/^clear_/, "clear ").replace(/_/g, " "));
      return `Edit ${entry.taskId}: ${fields.join(", ")}`;
    }
    case "move":
      return `Move ${entry.taskId}`;
    case "create":
      return `New task "${entry.input.title}"`;
    case "comment":
      return `Comment on ${entry.taskId}`;
  }
}

// What would be lost if the entry were discarded, so the owner can copy it.
export function entryText(entry: Entry): string | undefined {
  switch (entry.kind) {
    case "comment":
      return entry.body;
    case "create":
      return [entry.input.title, entry.input.body].filter(Boolean).join("\n\n");
    case "update":
      return (
        [entry.patch.title, entry.patch.summary, entry.patch.body].filter(Boolean).join("\n\n") ||
        undefined
      );
    case "move":
      return undefined;
  }
}

function refresh(qc: QueryClient, entry: Entry): void {
  void qc.invalidateQueries({ queryKey: queryKeys.tasksPrefix(entry.prefix) });
  if (entry.kind !== "create")
    void qc.invalidateQueries({ queryKey: queryKeys.task(entry.taskId) });
}

// Sends the entry again as it is (a failed one, or one waiting).
export async function retryEntry(qc: QueryClient, entry: Entry): Promise<void> {
  await updateEntry(entry.seq, { state: "pending", error: undefined });
  await flushQueue(qc);
}

// "Use mine" for a conflict: the edit goes out again against the server's
// current version, replacing what is there.
export async function overwriteWithMine(
  qc: QueryClient,
  entry: UpdateEntry,
  serverUpdatedAt: string,
): Promise<void> {
  await updateEntry(entry.seq, {
    state: "pending",
    error: undefined,
    baseUpdatedAt: serverUpdatedAt,
  });
  await flushQueue(qc);
}

// Drops the entry and the edit it showed on screen.
export async function discardEntry(qc: QueryClient, entry: Entry): Promise<void> {
  await removeEntry(entry.seq);
  refresh(qc, entry);
}
