import { afterEach, expect, test, vi } from "vitest";
import { isOnline, markNetworkError, markNetworkOk } from "./lib/online";
import { followNetworkReports, recoverFromDeploys, swUrl } from "./pwa";
import { networkReportType } from "./sw/apiFallback";

afterEach(() => {
  markNetworkOk();
});

function fakePage() {
  const reload = vi.fn();
  const page = Object.assign(new EventTarget(), { location: { reload } });
  return { page, reload };
}

function fakeContainer(controller: object | null) {
  return Object.assign(new EventTarget(), { controller }) as unknown as ServiceWorkerContainer;
}

test("aChunkThatFailsToLoadReloadsThePage", () => {
  const { page, reload } = fakePage();
  recoverFromDeploys(page, undefined);

  page.dispatchEvent(new Event("vite:preloadError"));

  expect(reload).toHaveBeenCalledTimes(1);
});

test("aNewWorkerTakingOverReloadsOnce", () => {
  const { page, reload } = fakePage();
  const container = fakeContainer({});
  recoverFromDeploys(page, container);

  container.dispatchEvent(new Event("controllerchange"));
  container.dispatchEvent(new Event("controllerchange"));

  expect(reload).toHaveBeenCalledTimes(1);
});

test("theFirstInstallDoesNotReload", () => {
  const { page, reload } = fakePage();
  const container = fakeContainer(null);
  recoverFromDeploys(page, container);

  container.dispatchEvent(new Event("controllerchange"));

  expect(reload).not.toHaveBeenCalled();
});

test("theWorkerUrlCarriesTheBasePath", () => {
  expect(swUrl("/", "https://h")).toBe("https://h/sw.js");
  expect(swUrl("/pv/", "https://h")).toBe("https://h/pv/sw.js");
});

function report(container: EventTarget, data: unknown) {
  container.dispatchEvent(new MessageEvent("message", { data }));
}

test("aLateAnswerFromTheServerMarksOnlineAndRefetches", () => {
  const container = new EventTarget();
  const refetch = vi.fn();
  followNetworkReports(container, refetch);
  markNetworkError();

  report(container, { type: networkReportType, ok: true });

  expect(isOnline()).toBe(true);
  expect(refetch).toHaveBeenCalledTimes(1);
});

test("aLateFailureMarksOffline", () => {
  const container = new EventTarget();
  const refetch = vi.fn();
  followNetworkReports(container, refetch);

  report(container, { type: networkReportType, ok: false });

  expect(isOnline()).toBe(false);
  expect(refetch).not.toHaveBeenCalled();
});

test("otherWorkerMessagesAreIgnored", () => {
  const container = new EventTarget();
  const refetch = vi.fn();
  followNetworkReports(container, refetch);
  markNetworkError();

  report(container, { type: "something-else", ok: true });
  report(container, null);

  expect(isOnline()).toBe(false);
  expect(refetch).not.toHaveBeenCalled();
});
