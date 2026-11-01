import type { AgentEvent } from "../../api/types";
import type { TimelineItem } from "./timeline";
import { contextUsage } from "./usage";

function cardPending(items: TimelineItem[]): boolean {
  return items.some(
    (item) =>
      (item.kind === "card" && item.pending) ||
      (item.kind === "tool" && cardPending(item.children)),
  );
}

// Whether the loaded tail lacks something the view must show: the card the
// agent waits on, or the inputs of the context meter.
export function needsOlder(items: TimelineItem[], events: AgentEvent[], state: string): boolean {
  if (state === "requires_action" && !cardPending(items)) return true;
  const usage = contextUsage(events);
  return usage.tokens === null || usage.window === null;
}
