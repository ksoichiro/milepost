import { useSyncExternalStore } from "react";

let requested: string | null = null;
const listeners = new Set<() => void>();

export function requestReview(taskId: string, sessionId: string) {
  requested = `${taskId}:${sessionId}`;
  listeners.forEach((listener) => listener());
}

export function takeReviewRequest() {
  requested = null;
  listeners.forEach((listener) => listener());
}

export function useReviewRequested(taskId: string, sessionId: string) {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    () => requested === `${taskId}:${sessionId}`,
  );
}
