export type Side = "before" | "after";

type Box = { top: number; height: number };

// The dragged row lands before the row it is over while its center is above
// that row's center, and after it otherwise.
export function sideOf(activeRect: Box, overRect: Box): Side {
  const active = activeRect.top + activeRect.height / 2;
  const over = overRect.top + overRect.height / 2;
  return active < over ? "before" : "after";
}

// The side comes from the pointer, not from the dragged element's rect: the
// overlay sits wherever the user grabbed the row, so its center can be well
// away from the pointer. pointerY is the newest clientY (see useLatestPointerY),
// compared with the target rect on screen as it is now, so neither scrolling
// during the drag nor dnd-kit's delta, which lags a frame behind the scroll,
// can shift the result. null when the position or the target rect is unknown,
// so the caller falls back to the last side it saw.
export function sideOfPointer(
  event: { over: { rect: Box } | null },
  pointerY: number | null,
): Side | null {
  const over = event.over?.rect;
  if (typeof pointerY !== "number" || !over) return null;
  return sideOf({ top: pointerY, height: 0 }, over);
}
