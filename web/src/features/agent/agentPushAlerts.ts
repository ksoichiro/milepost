import { useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { getPreferences } from "../../lib/preferences";
import { syncPush } from "../../lib/push";

// How long a pushed notification for an open task stays, as for refine.
const attendedAlertMs = 10000;

const same = (a: string, b: string) => a.toUpperCase() === b.toUpperCase();

async function closeWhere(filter: (n: Notification) => boolean, tag?: string): Promise<void> {
  // Closing is best effort: a failure only leaves a notification showing.
  try {
    const registration = await navigator.serviceWorker.getRegistration();
    const list = await registration?.getNotifications(tag === undefined ? undefined : { tag });
    for (const notification of list ?? []) if (filter(notification)) notification.close();
  } catch {
    // See above.
  }
}

// Pushes are shown by the service worker, which cannot know whether the owner
// is looking at the task. The page closes them: after a short while when the
// task is open, and right away when the task is opened later.
export function useAgentPushAlerts(): void {
  const openId = useRouterState({
    select: (s) => /^\/p\/[^/]+\/tasks\/([^/]+)/.exec(s.location.pathname)?.[1],
  });
  const openRef = useRef(openId);

  useEffect(() => {
    const { pushQuietStart, pushQuietEnd } = getPreferences();
    void syncPush({ start: pushQuietStart, end: pushQuietEnd });
  }, []);

  useEffect(() => {
    openRef.current = openId;
    if (openId === undefined || !("serviceWorker" in navigator)) return;
    void closeWhere((n) => {
      const id = (n.data as { displayId?: string } | null)?.displayId;
      return id !== undefined && same(id, openId);
    });
  }, [openId]);

  useEffect(() => {
    if (!("serviceWorker" in navigator)) return;
    const timers = new Set<ReturnType<typeof setTimeout>>();
    const onMessage = (event: MessageEvent) => {
      const message = event.data as { type?: string; displayId?: string; tag?: string } | null;
      // Agent and refine pushes are handled alike: both belong to a task.
      if (message?.type !== "agent-push" && message?.type !== "refine-push") return;
      if (!message.displayId || !message.tag) return;
      const { displayId, tag } = message;
      // The open task is read when the timer fires, not when the push came.
      const timer = setTimeout(() => {
        timers.delete(timer);
        const open = openRef.current;
        if (open === undefined || !same(open, displayId)) return;
        void closeWhere(() => true, tag);
      }, attendedAlertMs);
      timers.add(timer);
    };
    const worker = navigator.serviceWorker;
    worker.addEventListener("message", onMessage);
    return () => {
      worker.removeEventListener("message", onMessage);
      for (const timer of timers) clearTimeout(timer);
    };
  }, []);
}
