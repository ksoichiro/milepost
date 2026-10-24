import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll } from "vitest";
import { server } from "./server";

// jsdom has no layout, so scrollTo only logs "not implemented"; the router's
// scroll restoration calls it on every navigation.
window.scrollTo = () => {};

beforeAll(() => {
  // MSW 3 calls this option onUnhandledFrame (onUnhandledRequest in MSW 2).
  server.listen({ onUnhandledFrame: "error" });
});

// Testing Library only auto-cleans when test globals are enabled; they are
// off here, so unmount rendered trees explicitly between tests.
afterEach(() => {
  cleanup();
  server.resetHandlers();
  localStorage.clear();
});

afterAll(() => {
  server.close();
});
