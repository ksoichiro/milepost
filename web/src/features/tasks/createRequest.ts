import { useSyncExternalStore } from "react";

// A one-shot signal from the palette to the list: "start creating a task".
// The list may not be mounted yet (the palette navigates first), so the
// request waits until the list takes it.
let requested = false;
const listeners = new Set<() => void>();

function set(next: boolean) {
  if (requested === next) return;
  requested = next;
  for (const listener of listeners) listener();
}

export function requestCreate(): void {
  set(true);
}

export function takeCreateRequest(): void {
  set(false);
}

export function useCreateRequested(): boolean {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => requested,
  );
}
