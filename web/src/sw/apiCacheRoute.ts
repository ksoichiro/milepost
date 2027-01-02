// Runs inside the service worker: vite.config.ts hands it to Workbox as the
// urlPattern of the API cache, and Workbox serializes it into the worker as
// source. It must therefore not refer to anything outside itself.

// Which requests the NetworkFirst API cache handles: GET requests under the
// API prefix, except the agent event stream, agent images and the updater. The stream is a
// response that never ends; caching it would buffer it forever and a fallback
// would replay stale events as if they were live. Images are large and the
// page keeps them as blob URLs; in this cache they would evict the task list
// and detail entries (maxEntries) and bloat Cache Storage. The state of a server
// update is left out because the server is down for part of it: a saved answer
// would show an old step instead of "Reconnecting". Terminals are left out because
// what they print may hold secrets and is kept nowhere.
export const cachedApiRequest = ({ url, request }: { url: URL; request: Request }): boolean => {
  // The worker's own URL carries the base, so the API prefix is derived
  // from it.
  const api = new URL("api/v1/", self.location.href).pathname;
  if (request.method !== "GET" || !url.pathname.startsWith(api)) return false;
  const rest = url.pathname.slice(api.length);
  return (
    !/^agent-sessions\/.+\/stream$/.test(rest) &&
    !/^agent-sessions\/[^/]+\/images\/[^/]+$/.test(rest) &&
    !/^updater(\/|$)/.test(rest) &&
    !/^terminals(\/|$)/.test(rest)
  );
};
