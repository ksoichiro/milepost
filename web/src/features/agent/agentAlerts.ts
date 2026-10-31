import { useNavigate, useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { useAgentAttention } from "../../api/queries";
import type { components } from "../../api/schema";
import { notificationSupport, notify } from "../../lib/notifications";
import { usePreferences } from "../../lib/preferences";

type Attention = components["schemas"]["AgentAttention"];

// How long a notification for an open task stays, as for refine.
const attendedAlertMs = 10000;

const key = (id: string) => id.toUpperCase();

// Notifications raised while the task was not open, by display ID. Opening
// the task later answers them, so they are closed then.
const unattended = new Map<string, Notification>();

// The text a waiting badge is announced with; undefined for working, which
// does not notify. The tab labels of the agent design, with stopped read as
// its Your turn badge.
export function attentionLabel(item: Attention): string | undefined {
  switch (item.badge) {
    case "needs_you":
      return item.question ? "Question" : "Approval needed";
    case "your_turn":
      return "Your turn";
    case "failed":
      return "Failed";
    default:
      return undefined;
  }
}

export function useAgentAlerts(): void {
  const navigate = useNavigate();
  const { agentNotifications } = usePreferences();
  const on = agentNotifications && notificationSupport() === "granted";
  const { data: items, dataUpdatedAt } = useAgentAttention(on);
  // Session and badge last seen per task; undefined until a response after
  // turning on sets the baseline, so states already waiting do not notify.
  const previous = useRef<Map<string, string> | undefined>(undefined);
  // A response cached before turning on (it was off in between) must not
  // become the baseline: the changes since then would be lost or replayed.
  const enabledAt = useRef(0);
  const openId = useRouterState({
    select: (s) => /^\/p\/[^/]+\/tasks\/([^/]+)/.exec(s.location.pathname)?.[1],
  });
  const openRef = useRef(openId);

  useEffect(() => {
    previous.current = undefined;
    if (on) enabledAt.current = Date.now();
  }, [on]);

  useEffect(() => {
    openRef.current = openId;
    if (openId === undefined) return;
    unattended.get(key(openId))?.close();
    unattended.delete(key(openId));
  }, [openId]);

  useEffect(() => {
    if (!on || items === undefined || dataUpdatedAt < enabledAt.current) return;
    const before = previous.current;
    const seen = (item: Attention) => `${item.session_id}:${item.badge}`;
    previous.current = new Map(items.map((item) => [key(item.display_id), seen(item)]));
    if (before === undefined) return;
    for (const item of items) {
      const label = attentionLabel(item);
      // The same session keeping its badge (idle to stopped) is no news.
      if (label === undefined || before.get(key(item.display_id)) === seen(item)) continue;
      // Tagged by session and badge, so every open tab announcing the change
      // yields one notification.
      const shown = notify(`${label}: ${item.display_id}`, {
        body: item.title,
        tag: `agent-${item.session_id}-${item.badge}`,
      });
      if (shown === null) continue;
      shown.onclick = () => {
        window.focus();
        shown.close();
        void navigate({
          to: "/p/$prefix/tasks/$id",
          params: { prefix: item.project_prefix, id: item.display_id },
          search: (current: Record<string, unknown>) => ({ ...current, tab: "agent" }),
        });
      };
      const attended =
        openRef.current !== undefined && key(openRef.current) === key(item.display_id);
      if (attended) setTimeout(() => shown.close(), attendedAlertMs);
      else unattended.set(key(item.display_id), shown);
    }
  }, [items, dataUpdatedAt, on, navigate]);
}
