import { act } from "@testing-library/react";
import { afterEach } from "vitest";

type Listener = (event: MediaQueryListEvent) => void;

const original = window.matchMedia;
const listeners = new Set<{ query: string; list: MediaQueryList; fn: Listener }>();
let currentWidth = 1280;

// Only the queries the app uses: (max-width: Npx), (min-width: Npx) and
// (pointer: fine|coarse). A tablet-sized or wider viewport stands for a mouse.
function matches(query: string, width: number): boolean {
  if (/\(pointer:\s*fine\)/.test(query)) return width >= 768;
  if (/\(pointer:\s*coarse\)/.test(query)) return width < 768;
  const max = /\(max-width:\s*(\d+)px\)/.exec(query);
  if (max) return width <= Number(max[1]);
  const min = /\(min-width:\s*(\d+)px\)/.exec(query);
  if (min) return width >= Number(min[1]);
  return false;
}

// jsdom has no matchMedia. This installs a stub that answers width queries for
// the given viewport width and notifies change listeners when it moves.
export function mockViewport(width: number): void {
  currentWidth = width;
  for (const entry of listeners) {
    const next = matches(entry.query, width);
    if (next !== Reflect.get(entry.list, "matches")) {
      Reflect.set(entry.list, "matches", next);
      act(() => entry.fn({ matches: next, media: entry.query } as MediaQueryListEvent));
    }
  }
  window.matchMedia = ((query: string) => {
    const list = {
      media: query,
      matches: matches(query, currentWidth),
      onchange: null,
      addEventListener: (_: string, fn: Listener) => listeners.add({ query, list, fn }),
      removeEventListener: (_: string, fn: Listener) => {
        for (const entry of listeners) if (entry.fn === fn) listeners.delete(entry);
      },
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    } as unknown as MediaQueryList;
    return list;
  }) as typeof window.matchMedia;
}

afterEach(() => {
  listeners.clear();
  if (original === undefined) Reflect.deleteProperty(window, "matchMedia");
  else window.matchMedia = original;
});
