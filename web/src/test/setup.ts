import "@testing-library/jest-dom/vitest";
import "fake-indexeddb/auto";
import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll } from "vitest";
import { setShortcutOverlayOpen } from "../features/palette/paletteState";
import { resetQueueForTests } from "../offline/queue";
import { resetFixtures } from "./handlers";
import { server } from "./server";

// The 1 s default is too short for a first render when the machine is busy
// (several worktrees running make ci at once): unrelated findBy calls time
// out. A passing wait returns as soon as the element shows, so this only
// costs time on a real failure. testTimeout in vitest.config.ts stays above it.
configure({ asyncUtilTimeout: 5000 });

// jsdom has no layout, so scrollTo only logs "not implemented"; the router's
// scroll restoration calls it on every navigation.
window.scrollTo = () => {};

// Radix Popover sizes itself with ResizeObserver, which jsdom leaves out.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};

// CodeMirror measures text through Range rects, which jsdom leaves out.
Range.prototype.getBoundingClientRect ??= () => new DOMRect();
Range.prototype.getClientRects ??= () =>
  Object.assign([], { item: () => null }) as unknown as DOMRectList;

beforeAll(() => {
  // MSW 3 calls this option onUnhandledFrame (onUnhandledRequest in MSW 2).
  server.listen({ onUnhandledFrame: "error" });
});

// Testing Library only auto-cleans when test globals are enabled; they are
// off here, so unmount rendered trees explicitly between tests.
afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetFixtures();
  localStorage.clear();
  resetQueueForTests();
  // Module state: an overlay left open would block the next test.
  setShortcutOverlayOpen(false);
});

afterAll(() => {
  server.close();
});
