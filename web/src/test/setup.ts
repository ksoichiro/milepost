import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll } from "vitest";
import { resetFixtures } from "./handlers";
import { server } from "./server";

// jsdom has no layout, so scrollTo only logs "not implemented"; the router's
// scroll restoration calls it on every navigation.
window.scrollTo = () => {};

// Radix Popover sizes itself with ResizeObserver, which jsdom leaves out.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};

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
});

afterAll(() => {
  server.close();
});
