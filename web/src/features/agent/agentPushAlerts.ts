import { useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { getPreferences } from "../../lib/preferences";
import { syncPush } from "../../lib/push";

// How long a pushed notification for an open task or chat stays, as for refine.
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

type Opened = { kind: "task" | "chat"; id: string };

type Pushed = { kind?: string; displayId?: string; sessionId?: string };

// Display IDs are typed by hand in URLs, so their case may differ; session
// IDs only come from links and match exactly.
function concerns(pushed: Pushed | null | undefined, open: Opened | undefined): boolean {
  if (pushed == null || open === undefined) return false;
  if (pushed.kind === "chat") {
    return open.kind === "chat" && pushed.sessionId !== undefined && pushed.sessionId === open.id;
  }
  return open.kind === "task" && pushed.displayId !== undefined && same(pushed.displayId, open.id);
}

// Pushes are shown by the service worker, which cannot know whether the owner
// is looking at the task or the chat. The page closes them: after a short
// while when it is open, and right away when it is opened later.
export function useAgentPushAlerts(): void {
  const openTask = useRouterState({
    select: (s) => /^\/p\/[^/]+\/tasks\/([^/]+)/.exec(s.location.pathname)?.[1],
  });
  const openChat = useRouterState({
    select: (s) => /^\/p\/[^/]+\/ask\/([^/]+)/.exec(s.location.pathname)?.[1],
  });
  const open: Opened | undefined =
    openTask !== undefined
      ? { kind: "task", id: openTask }
      : openChat !== undefined
        ? { kind: "chat", id: openChat }
        : undefined;
  const openRef = useRef(open);

  useEffect(() => {
    const { pushQuietStart, pushQuietEnd } = getPreferences();
    void syncPush({ start: pushQuietStart, end: pushQuietEnd });
  }, []);

  useEffect(() => {
    openRef.current = open;
    if (open === undefined || !("serviceWorker" in navigator)) return;
    void closeWhere((n) => concerns(n.data as Pushed | null, open));
    // open is rebuilt on every render; the strings it comes from are what change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openTask, openChat]);

  useEffect(() => {
    if (!("serviceWorker" in navigator)) return;
    const timers = new Set<ReturnType<typeof setTimeout>>();
    const onMessage = (event: MessageEvent) => {
      const message = event.data as (Pushed & { type?: string; tag?: string }) | null;
      // Agent and refine pushes are handled alike: both belong to a task, and a
      // chat push is an agent push that names its kind.
      if (message?.type !== "agent-push" && message?.type !== "refine-push") return;
      if (!message.tag) return;
      const pushed: Pushed =
        message.kind === "chat"
          ? { kind: "chat", sessionId: message.sessionId }
          : { displayId: message.displayId };
      if (!(pushed.sessionId || pushed.displayId)) return;
      const { tag } = message;
      // The open task or chat is read when the timer fires, not when the push came.
      const timer = setTimeout(() => {
        timers.delete(timer);
        if (!concerns(pushed, openRef.current)) return;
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
