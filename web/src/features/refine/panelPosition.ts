import type { CSSProperties } from "react";

export type Variant = "rail" | "topbar";

// The panels of the top bar indicators are fixed-positioned from the trigger's
// rectangle because the rail scrolls (overflow) and would clip an absolutely
// positioned child. They are portaled to body: the sticky rail makes its own
// stacking context, which would keep the panel's z-index below positioned
// elements of the task list.
// A top bar in the lower half of the window (the phone bar kept at the bottom)
// opens the panel upward, where it stays on screen.
// The rail indicators sit side by side, so "beside the trigger" would cover the
// icons to its right. The rail version opens beside the rail (its right edge)
// when `railRight` is given.
export function panelPosition(variant: Variant, rect: DOMRect, railRight?: number): CSSProperties {
  if (variant === "rail") {
    return { left: (railRight ?? rect.right) + 8, bottom: window.innerHeight - rect.bottom };
  }
  const right = window.innerWidth - rect.right;
  return rect.top > window.innerHeight / 2
    ? { bottom: window.innerHeight - rect.top + 4, right }
    : { top: rect.bottom + 4, right };
}

export function panelPositionFor(variant: Variant, trigger: HTMLElement): CSSProperties {
  const rail = variant === "rail" ? trigger.closest("aside") : null;
  return panelPosition(
    variant,
    trigger.getBoundingClientRect(),
    rail?.getBoundingClientRect().right,
  );
}
