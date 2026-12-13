import { storageKey } from "../../lib/base";

// The desktop detail pane is half of the window by default. The owner may drag
// the divider, within these bounds: the Agent tab needs the minimum, and the
// maximum keeps the list readable on wide windows.
export const detailMinWidth = 560;
export const detailMaxWidth = 960;
export const detailKeyStep = 16;
// The list keeps at least this much, mirrored by the CSS grid column.
export const listMinWidth = 320;

const key = storageKey("milepost.detailWidth");

// container is the page width: a narrow window caps the pane below the
// maximum, but never below the minimum.
export function clampDetailWidth(width: number, container?: number): number {
  const max =
    container === undefined
      ? detailMaxWidth
      : Math.max(detailMinWidth, Math.min(detailMaxWidth, container - listMinWidth));
  return Math.min(max, Math.max(detailMinWidth, Math.round(width)));
}

// Storage can be disabled or full, and a width is a convenience, so failures
// are swallowed and an invalid value reads as "not set".
export function storedDetailWidth(): number | null {
  try {
    const raw = localStorage.getItem(key);
    if (raw === null) return null;
    const width = Number(raw);
    return Number.isFinite(width) ? clampDetailWidth(width) : null;
  } catch {
    return null;
  }
}

export function rememberDetailWidth(width: number | null): void {
  try {
    if (width === null) localStorage.removeItem(key);
    else localStorage.setItem(key, String(clampDetailWidth(width)));
  } catch {
    // See storedDetailWidth.
  }
}
