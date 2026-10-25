export type Side = "before" | "after";

type Box = { top: number; height: number };

// The dragged row lands before the row it is over while its center is above
// that row's center, and after it otherwise.
export function sideOf(activeRect: Box, overRect: Box): Side {
  const active = activeRect.top + activeRect.height / 2;
  const over = overRect.top + overRect.height / 2;
  return active < over ? "before" : "after";
}

// The part of a dnd-kit DragMoveEvent or DragEndEvent this reads.
type PointerDrag = {
  activatorEvent: Event | null;
  delta: { y: number };
  over: { rect: Box } | null;
};

// The side comes from the pointer, not from the dragged element's rect: the
// overlay sits wherever the user grabbed the row, so its center can be well
// away from the pointer. null when the start position or the target rect is
// unknown, so the caller falls back to the last side it saw.
export function sideOfPointer(event: PointerDrag): Side | null {
  const start = (event.activatorEvent as PointerEvent | null)?.clientY;
  const over = event.over?.rect;
  if (typeof start !== "number" || !over) return null;
  return sideOf({ top: start + event.delta.y, height: 0 }, over);
}
