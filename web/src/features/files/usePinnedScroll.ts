import { useCallback, useEffect, useRef, type RefObject } from "react";

const pinMs = 3000;

// Scrolls to an element and holds it there while the content above and below
// it still loads and changes its height. The reader taking over (or a few
// seconds) ends the hold, so it never pulls the page away from them.
export function usePinnedScroll(container: RefObject<Element | null>): (target: Element) => void {
  const release = useRef<() => void>(undefined);
  useEffect(() => () => release.current?.(), []);
  return useCallback(
    (target: Element) => {
      release.current?.();
      // jsdom has no scrollIntoView.
      const align = () => target.scrollIntoView?.({ block: "start" });
      align();
      if (container.current === null) return;
      const observer = new ResizeObserver(align);
      observer.observe(container.current);
      const events = ["wheel", "touchstart", "pointerdown", "keydown"] as const;
      const stop = () => {
        observer.disconnect();
        clearTimeout(timer);
        for (const name of events) window.removeEventListener(name, stop);
      };
      const timer = setTimeout(stop, pinMs);
      for (const name of events) window.addEventListener(name, stop, { passive: true });
      release.current = stop;
    },
    [container],
  );
}
