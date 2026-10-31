// Runs inside the service worker: vite.config.ts hands it to Workbox as the
// urlPattern of the API cache, and Workbox serializes it into the worker as
// source. It must therefore not refer to anything outside itself.

// Which requests the NetworkFirst API cache handles: GET requests under the
// API prefix, except the agent event stream. The stream is a response that
// never ends; caching it would buffer it forever and a fallback would replay
// stale events as if they were live.
export const cachedApiRequest = ({ url, request }: { url: URL; request: Request }): boolean => {
  // The worker's own URL carries the base, so the API prefix is derived
  // from it.
  const api = new URL("api/v1/", self.location.href).pathname;
  if (request.method !== "GET" || !url.pathname.startsWith(api)) return false;
  return !/^agent-sessions\/.+\/stream$/.test(url.pathname.slice(api.length));
};
