import { afterEach, expect, test, vi } from "vitest";
import { isOnline, markNetworkError, markNetworkOk } from "./lib/online";
import { followNetworkReports, recoverFromDeploys, reloadOntoNewBuild, swUrl } from "./pwa";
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

test("aLateAnswerToAnotherPageMarksOnlineWithoutRefetching", () => {
  const container = new EventTarget();
  const refetch = vi.fn();
  followNetworkReports(container, refetch);
  markNetworkError();

  report(container, { type: networkReportType, ok: true, own: false, startedAt: 5 });

  expect(isOnline()).toBe(true);
  expect(refetch).not.toHaveBeenCalled();
});

test("aLateAnswerFromTheServerMarksOnlineAndRefetches", () => {
  const container = new EventTarget();
  const refetch = vi.fn();
  followNetworkReports(container, refetch);
  markNetworkError();

  report(container, { type: networkReportType, ok: true, own: true, startedAt: 5 });

  expect(isOnline()).toBe(true);
  expect(refetch).toHaveBeenCalledExactlyOnceWith(5);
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

type FakeRegistration = {
  installing: object | null;
  waiting: object | null;
  update: () => Promise<void>;
};

function fakeWorkerContainer(
  registration: FakeRegistration | undefined,
  controller: object | null = {},
) {
  return Object.assign(new EventTarget(), {
    controller,
    getRegistration: () => Promise.resolve(registration),
  }) as unknown as EventTarget & NonNullable<Parameters<typeof reloadOntoNewBuild>[1]>;
}

test("reloadOntoNewBuildWaitsForTheNewWorkerToTakeControl", async () => {
  const { page, reload } = fakePage();
  const container = fakeWorkerContainer({
    installing: {},
    waiting: null,
    update: () => Promise.resolve(),
  });

  const done = reloadOntoNewBuild(page, container, 10_000);
  await Promise.resolve();
  await Promise.resolve();
  expect(reload).not.toHaveBeenCalled();

  container.dispatchEvent(new Event("controllerchange"));
  await done;
  expect(reload).toHaveBeenCalledTimes(1);
});

test("reloadOntoNewBuildReloadsAtOnceWhenNoNewWorkerIsFound", async () => {
  const { page, reload } = fakePage();
  const container = fakeWorkerContainer({
    installing: null,
    waiting: null,
    update: () => Promise.resolve(),
  });

  await reloadOntoNewBuild(page, container, 10_000);

  expect(reload).toHaveBeenCalledTimes(1);
});

test("reloadOntoNewBuildReloadsAtOnceWithoutAWorker", async () => {
  const { page: noContainerPage, reload: noContainerReload } = fakePage();
  await reloadOntoNewBuild(noContainerPage, undefined, 10_000);
  expect(noContainerReload).toHaveBeenCalledTimes(1);

  const { page: uncontrolledPage, reload: uncontrolledReload } = fakePage();
  await reloadOntoNewBuild(uncontrolledPage, fakeWorkerContainer(undefined, null), 10_000);
  expect(uncontrolledReload).toHaveBeenCalledTimes(1);

  const { page: unregisteredPage, reload: unregisteredReload } = fakePage();
  await reloadOntoNewBuild(unregisteredPage, fakeWorkerContainer(undefined), 10_000);
  expect(unregisteredReload).toHaveBeenCalledTimes(1);
});

test("reloadOntoNewBuildReloadsWhenTheUpdateCheckFails", async () => {
  const { page, reload } = fakePage();
  const container = fakeWorkerContainer({
    installing: null,
    waiting: null,
    update: () => Promise.reject(new Error("offline")),
  });

  await reloadOntoNewBuild(page, container, 10_000);

  expect(reload).toHaveBeenCalledTimes(1);
});

test("reloadOntoNewBuildGivesUpWaitingAfterTheTimeout", async () => {
  vi.useFakeTimers();
  try {
    const { page, reload } = fakePage();
    const container = fakeWorkerContainer({
      installing: {},
      waiting: null,
      update: () => Promise.resolve(),
    });

    const done = reloadOntoNewBuild(page, container, 10_000);
    await vi.advanceTimersByTimeAsync(9_999);
    expect(reload).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    await done;
    expect(reload).toHaveBeenCalledTimes(1);
  } finally {
    vi.useRealTimers();
  }
});
