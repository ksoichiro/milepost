import type { RouterHistory } from "@tanstack/react-router";

let moved = false;

/** Remembers how the current page was reached. Called once per router. */
export function trackHistoryMoves(history: RouterHistory): void {
  moved = false;
  history.subscribe(({ action }) => {
    moved = action.type === "BACK" || action.type === "FORWARD" || action.type === "GO";
  });
}

/**
 * True when Back or Forward led to the current page, where the router restores
 * the scroll position. False after a link, a typed URL or a reload.
 */
export function arrivedByHistory(): boolean {
  return moved;
}
