export type Side = "before" | "after";

type Box = { top: number; height: number };

// The dragged row lands before the row it is over while its center is above
// that row's center, and after it otherwise.
export function sideOf(activeRect: Box, overRect: Box): Side {
  const active = activeRect.top + activeRect.height / 2;
  const over = overRect.top + overRect.height / 2;
  return active < over ? "before" : "after";
}
