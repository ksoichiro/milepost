import { afterEach, expect, test, vi } from "vitest";
import { apiFallbackPlugin, networkReportType } from "./apiFallback";

// Workbox hands each plugin one state object per request; the tests play the
// callbacks in the order NetworkFirst calls them.
function stubClients() {
  const postMessage = vi.fn();
  vi.stubGlobal("clients", { matchAll: vi.fn(async () => [{ postMessage }]) });
  return postMessage;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

const request = new Request("https://fuda.test/api/v1/projects");

test("aCacheFallbackAfterANetworkFailureIsMarkedAsAnError", async () => {
  const postMessage = stubClients();
  const state = {};

  await apiFallbackPlugin.fetchDidFail({ state });
  const response = await apiFallbackPlugin.cachedResponseWillBeUsed({
    cachedResponse: Response.json([]),
    state,
  });

  expect(response?.headers.get("X-Milepost-Cached")).toBe("error");
  expect(await response?.json()).toEqual([]);
  expect(postMessage).not.toHaveBeenCalled();
});

test("aCacheFallbackAfterATimeoutIsMarkedAsSlowAndTheLateAnswerIsReported", async () => {
  const postMessage = stubClients();
  const state = {};

  const response = await apiFallbackPlugin.cachedResponseWillBeUsed({
    cachedResponse: Response.json([]),
    state,
  });
  expect(response?.headers.get("X-Milepost-Cached")).toBe("timeout");
  expect(postMessage).not.toHaveBeenCalled();

  const late = Response.json([1]);
  expect(await apiFallbackPlugin.fetchDidSucceed({ request, response: late, state })).toBe(late);
  expect(postMessage).toHaveBeenCalledWith({ type: networkReportType, ok: true });
});

test("aLateFailureAfterATimeoutIsReportedAsOffline", async () => {
  const postMessage = stubClients();
  const state = {};

  await apiFallbackPlugin.cachedResponseWillBeUsed({ cachedResponse: Response.json([]), state });
  await apiFallbackPlugin.fetchDidFail({ state });

  expect(postMessage).toHaveBeenCalledWith({ type: networkReportType, ok: false });
});

test("aTimeoutWithNothingCachedWaitsForTheNetworkWithoutReporting", async () => {
  const postMessage = stubClients();
  const state = {};

  const response = await apiFallbackPlugin.cachedResponseWillBeUsed({
    cachedResponse: undefined,
    state,
  });
  await apiFallbackPlugin.fetchDidSucceed({ request, response: Response.json([]), state });

  expect(response).toBeUndefined();
  expect(postMessage).not.toHaveBeenCalled();
});

test("aTimelyAnswerIsNotReported", async () => {
  const postMessage = stubClients();

  await apiFallbackPlugin.fetchDidSucceed({ request, response: Response.json([]), state: {} });

  expect(postMessage).not.toHaveBeenCalled();
});
