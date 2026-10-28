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

// The worker answers a slow read from its cache and later posts how the
// network request ended (see src/sw/apiFallback.ts). A late success makes the
// cached data stale, so the caller refetches.
export function followNetworkReports(
  container: Pick<EventTarget, "addEventListener">,
  refetch: () => void,
): void {
  container.addEventListener("message", (event) => {
    const data: unknown = (event as MessageEvent).data;
    if (typeof data !== "object" || data === null) return;
    const { type, ok } = data as { type?: unknown; ok?: unknown };
    if (type !== networkReportType) return;
    if (ok === true) {
      markNetworkOk();
      refetch();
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
