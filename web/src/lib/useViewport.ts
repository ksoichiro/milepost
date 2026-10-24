import { useSyncExternalStore } from "react";

export type Viewport = "phone" | "tablet" | "desktop";

// Same breakpoints as the CSS modules (767px and 1023px).
const phoneQuery = "(max-width: 767px)";
const tabletQuery = "(max-width: 1023px)";

function subscribe(onChange: () => void): () => void {
  if (typeof window.matchMedia !== "function") return () => {};
  const lists = [window.matchMedia(phoneQuery), window.matchMedia(tabletQuery)];
  for (const list of lists) list.addEventListener("change", onChange);
  return () => {
    for (const list of lists) list.removeEventListener("change", onChange);
  };
}

// A string snapshot keeps useSyncExternalStore's equality check trivial.
function getSnapshot(): Viewport {
  if (typeof window.matchMedia !== "function") return "desktop";
  if (window.matchMedia(phoneQuery).matches) return "phone";
  if (window.matchMedia(tabletQuery).matches) return "tablet";
  return "desktop";
}

// jsdom and server rendering have no matchMedia, so they get the desktop layout.
export function useViewport(): Viewport {
  return useSyncExternalStore(subscribe, getSnapshot, () => "desktop");
}
