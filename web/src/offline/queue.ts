import { useSyncExternalStore } from "react";
import { storageKey } from "../lib/base";
import { dbAdd, dbAll, dbClear, dbDelete, dbPut } from "./db";
import type { Entry, NewEntry } from "./types";

// The queue as the page sees it: IndexedDB holds the truth, this mirror lets
// render code and query functions read it synchronously. Every change goes to
// IndexedDB first, so what the screen shows as queued is on the device.
let entries: readonly Entry[] = [];
let loading: Promise<void> | undefined;
const listeners = new Set<() => void>();

const channel =
  typeof BroadcastChannel === "undefined"
    ? undefined
    : new BroadcastChannel(storageKey("milepost-offline-queue"));

function notify(): void {
  for (const listener of listeners) listener();
}

function set(next: readonly Entry[]): void {
  entries = next;
  notify();
}

async function reload(): Promise<void> {
  set(await dbAll());
}

// Another tab changed the queue.
channel?.addEventListener("message", () => {
  void reload().catch(() => {});
});

function publish(next: readonly Entry[]): void {
  set(next);
  channel?.postMessage("changed");
}

// Reads the queue from IndexedDB once. A failure is not cached, so a later
// call tries again; callers that can live without the queue catch it.
export function loadQueue(): Promise<void> {
  loading ??= reload().catch((error: unknown) => {
    loading = undefined;
    throw error;
  });
  return loading;
}

export function getEntries(): readonly Entry[] {
  return entries;
}

export async function enqueue(entry: NewEntry): Promise<Entry> {
  await loadQueue();
  const row = { ...entry, queuedAt: new Date().toISOString(), state: "pending" as const };
  const seq = await dbAdd(row);
  const saved = { ...row, seq } as Entry;
  publish([...entries, saved]);
  return saved;
}

export async function updateEntry(seq: number, changes: Partial<Entry>): Promise<void> {
  const current = entries.find((entry) => entry.seq === seq);
  if (current === undefined) return;
  const next = { ...current, ...changes, seq } as Entry;
  // An error cleared by a retry must not linger as a key with undefined.
  if (next.error === undefined) delete next.error;
  if (!(await dbPut(next))) {
    // Another tab already sent or discarded it.
    publish(entries.filter((entry) => entry.seq !== seq));
    return;
  }
  publish(entries.map((entry) => (entry.seq === seq ? next : entry)));
}

export async function removeEntry(seq: number): Promise<void> {
  await dbDelete(seq);
  publish(entries.filter((entry) => entry.seq !== seq));
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useQueueEntries(): readonly Entry[] {
  return useSyncExternalStore(subscribe, getEntries);
}

export function subscribeQueue(listener: () => void): () => void {
  return subscribe(listener);
}

// Tests only: forget everything, in memory and on disk. The memory half is
// synchronous, so a test can reset in a hook without yielding to the event loop
// (some tests are sensitive to that); IndexedDB runs its transactions in order,
// so the clear still lands before whatever the next test writes.
export function resetQueueForTests(): void {
  loading = undefined;
  set([]);
  void dbClear().catch(() => {});
}

// Tests only: drop the in-memory mirror, as a page reload would.
export function resetMirrorForTests(): void {
  loading = undefined;
  set([]);
}
