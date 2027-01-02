import { expect, test } from "vitest";
import { cachedApiRequest } from "./apiCacheRoute";

function matches(path: string, method = "GET"): boolean {
  const url = new URL(path, self.location.href);
  return cachedApiRequest({ url, request: new Request(url, { method }) });
}

test("apiReadsAreCached", () => {
  expect(matches("api/v1/projects")).toBe(true);
  expect(matches("api/v1/agent-sessions/s1")).toBe(true);
  expect(matches("api/v1/agent-sessions/s1/events?after=3")).toBe(true);
});

test("writesAndOtherPathsAreNotCached", () => {
  expect(matches("api/v1/projects", "POST")).toBe(false);
  expect(matches("index.html")).toBe(false);
});

test("theAgentEventStreamIsNotCached", () => {
  expect(matches("api/v1/agent-sessions/s1/stream?after=12")).toBe(false);
  expect(matches("api/v1/agent-sessions/01JABCDEF/stream")).toBe(false);
});

test("agentImagesAreNotCached", () => {
  expect(matches("api/v1/agent-sessions/s1/images/abc123")).toBe(false);
  expect(matches("api/v1/agent-sessions/01JABCDEF/images/0f3a")).toBe(false);
});

test("theStateOfAServerUpdateIsNotCached", () => {
  expect(matches("api/v1/updater")).toBe(false);
  expect(matches("api/v1/updater/logs/20270101T000000Z.log")).toBe(false);
});

test("terminalsAreNotCached", () => {
  expect(matches("api/v1/terminals")).toBe(false);
  expect(matches("api/v1/terminals/01JABCDEF/stream?offset=0")).toBe(false);
});
