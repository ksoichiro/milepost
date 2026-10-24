import { useSyncExternalStore } from "react";

// navigator.onLine only knows about the local link. A request that fails at
// the network level (server down, Tailscale disconnected) is the other half,
// so the query cache reports those here.
let networkError = false;
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) listener();
}

export function markNetworkError(): void {
  if (networkError) return;
  networkError = true;
  emit();
}

export function markNetworkOk(): void {
  if (!networkError) return;
  networkError = false;
  emit();
}

export function isOnline(): boolean {
  return navigator.onLine && !networkError;
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  window.addEventListener("online", listener);
  window.addEventListener("offline", listener);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("online", listener);
    window.removeEventListener("offline", listener);
  };
}

export function useOnline(): boolean {
  return useSyncExternalStore(subscribe, isOnline);
}
