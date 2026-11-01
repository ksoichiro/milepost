import { type RefObject, useLayoutEffect, useState } from "react";

// Slow enough to read while it moves.
const SPEED_PX_PER_S = 40;
// How long the text rests at each end before it moves on.
const HOLD_MS = 2000;

const reducedMotionQuery = "(prefers-reduced-motion: reduce)";

function prefersReducedMotion(): boolean {
  if (typeof window.matchMedia !== "function") return false;
  return window.matchMedia(reducedMotionQuery).matches;
}

function scrollMs(shift: number): number {
  return (shift / SPEED_PX_PER_S) * 1000;
}

export function marqueeDuration(shift: number): number {
  return HOLD_MS * 2 + scrollMs(shift);
}

// Rest at the start, scroll to the end, rest there, then jump back: the next
// round begins with the rest at the start, so the text never runs backwards.
export function marqueeKeyframes(shift: number): Keyframe[] {
  const total = marqueeDuration(shift);
  return [
    { transform: "translateX(0px)", offset: 0 },
    { transform: "translateX(0px)", offset: HOLD_MS / total },
    { transform: `translateX(-${shift}px)`, offset: (HOLD_MS + scrollMs(shift)) / total },
    { transform: `translateX(-${shift}px)`, offset: 1 },
  ];
}

// How far the title's text runs past the field, or 0 when it fits or motion
// is reduced. The field cannot animate its own text, so this drives an
// overlay drawn over it.
export function useTitleOverflow(input: RefObject<HTMLInputElement | null>, text: string): number {
  const [shift, setShift] = useState(0);

  useLayoutEffect(() => {
    const element = input.current;
    if (element === null) return;
    const measure = () => {
      const overflow = element.scrollWidth - element.clientWidth;
      setShift(overflow > 0 && !prefersReducedMotion() ? overflow : 0);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [input, text]);

  return shift;
}
