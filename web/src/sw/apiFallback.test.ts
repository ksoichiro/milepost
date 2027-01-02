import { afterEach, expect, test, vi } from "vitest";
import { apiFallbackPlugin, networkReportType } from "./apiFallback";

// Workbox hands each plugin one state object per request; the tests play the
// callbacks in the order NetworkFirst calls them.
function stubClients() {
  const postMessage = vi.fn();
  vi.stubGlobal("clients", { matchAll: vi.fn(async () => [{ id: "this-page", postMessage }]) });
  return postMessage;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

const event = { clientId: "this-page" };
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

  const before = Date.now();
  await apiFallbackPlugin.handlerWillStart({ state });
  const after = Date.now();
  const response = await apiFallbackPlugin.cachedResponseWillBeUsed({
    cachedResponse: Response.json([]),
    state,
  });
  expect(response?.headers.get("X-Milepost-Cached")).toBe("timeout");
  expect(postMessage).not.toHaveBeenCalled();

  const late = Response.json([1]);
  expect(await apiFallbackPlugin.fetchDidSucceed({ event, request, response: late, state })).toBe(
    late,
  );
  expect(postMessage).toHaveBeenCalledWith({
    type: networkReportType,
    ok: true,
    own: true,
    startedAt: expect.any(Number),
  });
  const { startedAt } = postMessage.mock.calls[0]?.[0] as { startedAt: number };
  expect(startedAt).toBeGreaterThanOrEqual(before);
  expect(startedAt).toBeLessThanOrEqual(after);
});

test("aLateAnswerIsNotReportedAsOwnToAnotherPage", async () => {
  const postMessage = stubClients();
  const state = {};

  await apiFallbackPlugin.cachedResponseWillBeUsed({ cachedResponse: Response.json([]), state });
  await apiFallbackPlugin.fetchDidSucceed({
    event: { clientId: "another-page" },
    request,
    response: Response.json([]),
    state,
  });

  expect(postMessage).toHaveBeenCalledWith(expect.objectContaining({ ok: true, own: false }));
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
  await apiFallbackPlugin.fetchDidSucceed({ event, request, response: Response.json([]), state });

  expect(response).toBeUndefined();
  expect(postMessage).not.toHaveBeenCalled();
});

test("aTimelyAnswerIsNotReported", async () => {
  const postMessage = stubClients();

  await apiFallbackPlugin.fetchDidSucceed({
    event,
    request,
    response: Response.json([]),
    state: {},
  });

  expect(postMessage).not.toHaveBeenCalled();
});
