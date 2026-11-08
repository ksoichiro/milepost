import type { TimelineItem } from "./timeline";

// The key of the owner message that can be edited and redone, if any: the
// last one, while the agent waits for the owner or is stopped. The first
// message has no earlier conversation to return to, and a message with images
// would lose them in the edit, so neither is offered. Codex sessions cannot be
// rewound.
export function rewindTarget(
  items: TimelineItem[],
  state: string,
  backend: string,
): string | undefined {
  if (backend === "codex" || (state !== "idle" && state !== "stopped")) return undefined;
  const index = items.findLastIndex((item) => item.kind === "owner");
  const last = items[index];
  if (last?.kind !== "owner" || last.images.length > 0) return undefined;
  const replied = items
    .slice(0, index)
    .some((item) => item.kind === "text" || item.kind === "tool" || item.kind === "turn");
  return replied ? last["key"] : undefined;
}
