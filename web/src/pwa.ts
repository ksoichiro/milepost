import { basePath } from "./lib/base";
import { markNetworkError, markNetworkOk } from "./lib/online";
import { networkReportType } from "./sw/apiFallback";

type Page = Pick<EventTarget, "addEventListener"> & { location: Pick<Location, "reload"> };
type Container = Pick<ServiceWorkerContainer, "controller" | "addEventListener">;

// "autoUpdate" activates a new worker at once and drops the old precache
// while a page of the old build is still open. That page's next lazy import
// asks for an old hashed chunk the server no longer has, so it reloads onto
// the new build instead of breaking.
export function recoverFromDeploys(page: Page, container: Container | undefined): void {
  page.addEventListener("vite:preloadError", () => page.location.reload());
  if (container === undefined) return;
  // Without a controller this page is being claimed by its first worker,
  // which serves the build it already runs; reloading then would gain nothing.
  const hadController = container.controller !== null;
  let reloading = false;
  container.addEventListener("controllerchange", () => {
    if (!hadController || reloading) return;
    reloading = true;
    page.location.reload();
  });
}

type WorkerContainer = Pick<ServiceWorkerContainer, "controller" | "addEventListener"> & {
  getRegistration: () => Promise<
    Pick<ServiceWorkerRegistration, "installing" | "waiting" | "update"> | undefined
  >;
};

// How long Reload waits for a new worker before reloading anyway, so a worker
// that fails to install never leaves the button stuck.
export const newWorkerTimeoutMs = 15_000;

// Reload from the "Updated" notice. A plain reload while the old worker still
// controls the page gets the old precached index.html, and the new worker then
// takes over a few seconds later and reloads a second time (recoverFromDeploys).
// So when an update check finds a new worker, wait for it to take control and
// reload once onto the new build. Calling reload here as well as in
// recoverFromDeploys starts the same single navigation.
export async function reloadOntoNewBuild(
  page: Pick<Page, "location">,
  container: WorkerContainer | undefined,
  timeoutMs: number,
): Promise<void> {
  const reload = () => page.location.reload();
  if (container === undefined || container.controller === null) return reload();
  try {
    const registration = await container.getRegistration();
    if (registration === undefined) return reload();
    await registration.update();
    // A deploy that changed only the Go side leaves sw.js as it was, so no new
    // worker shows up and there is nothing to wait for.
    if (registration.installing === null && registration.waiting === null) return reload();
  } catch {
    return reload();
  }
  await new Promise<void>((resolve) => {
    const timer = setTimeout(resolve, timeoutMs);
    container.addEventListener("controllerchange", () => {
      clearTimeout(timer);
      resolve();
    });
  });
  reload();
}

// The worker answers a slow read from its cache and later posts how the
// network request ended (see src/sw/apiFallback.ts). A late success makes the
// cached data stale, so the caller refetches. Only for this page's own requests:
// every open tab gets the report, and tabs that refetched for each other would
// never stop while the server is slow.
export function followNetworkReports(
  container: Pick<EventTarget, "addEventListener">,
  refetch: (startedAt: number) => void,
): void {
  container.addEventListener("message", (event) => {
    const data: unknown = (event as MessageEvent).data;
    if (typeof data !== "object" || data === null) return;
    const { type, ok, own, startedAt } = data as {
      type?: unknown;
      ok?: unknown;
      own?: unknown;
      startedAt?: unknown;
    };
    if (type !== networkReportType) return;
    if (ok === true) {
      markNetworkOk();
      if (own === true && typeof startedAt === "number") refetch(startedAt);
    } else {
      markNetworkError();
    }
  });
}

// The worker lives at the base so its default scope is the base and a preview
// never controls another instance on the same origin.
export function swUrl(base: string, origin: string): string {
  return `${origin}${base}sw.js`;
}

// A service worker needs a secure context (the Tailscale HTTPS URL), and the
// dev server must keep serving fresh modules, so it is production-only.
//
// Registered by hand instead of through virtual:pwa-register, which imports
// workbox-window (not installed). registerType "autoUpdate" alone only adds a
// SKIP_WAITING message handler that workbox-window would call, so the worker
// is built with skipWaiting and clientsClaim set directly (vite.config.ts);
// a plain register is then enough for updates to apply.
if (import.meta.env.PROD) {
  const sw =
    window.isSecureContext && "serviceWorker" in navigator ? navigator.serviceWorker : undefined;
  recoverFromDeploys(window, sw);
  if (sw !== undefined) void sw.register(swUrl(basePath, location.origin));
}
