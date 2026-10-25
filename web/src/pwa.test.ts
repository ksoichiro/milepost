import { expect, test, vi } from "vitest";
import { recoverFromDeploys, swUrl } from "./pwa";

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
