import type { CSSProperties } from "react";

// An empty color falls back to the muted foreground in CSS.
export function labelStyle(color: string): CSSProperties {
  return color === "" ? {} : ({ "--label-color": color } as CSSProperties);
}
