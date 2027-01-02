// Runs inside the service worker: vite.config.ts hands the plugin to Workbox,
// which serializes each callback into the worker as source. The callbacks
// must therefore not refer to anything outside themselves, not even to the
// constants below.

export const networkReportType = "milepost-network";

type State = { failed?: boolean; servedFromCache?: boolean; startedAt?: number };
// The FetchEvent of the request. Workbox types it as its base class.
type RequestEvent = { clientId?: string };
type WorkerClients = {
  clients: { matchAll(): Promise<Array<{ id: string; postMessage(message: unknown): void }>> };
};

// NetworkFirst reads the cache when the network failed or when it took longer
// than the timeout. Only the first means the server is unreachable, so the
// fallback is marked with the reason: "error" makes the API client show the
// offline state, "timeout" does not. After a timeout the network request
// keeps going; how it ends is posted to the pages, which mark themselves
// online and refetch, or offline. A success also says when the request started
// and whether the page that gets the message made it, so that a page does not
// refetch for the answers to its own refetch (see src/lib/lateAnswers.ts).
// Workbox shares `state` between the callbacks of one request, and calls
// fetchDidFail before reading the cache.
export const apiFallbackPlugin = {
  handlerWillStart: async ({ state }: { state?: State }): Promise<void> => {
    if (state) state.startedAt = Date.now();
  },
  fetchDidFail: async ({ state }: { state?: State }): Promise<void> => {
    if (!state) return;
    if (!state.servedFromCache) {
      state.failed = true;
      return;
    }
    const pages = await (self as unknown as WorkerClients).clients.matchAll();
    for (const page of pages) page.postMessage({ type: "milepost-network", ok: false });
  },
  fetchDidSucceed: async ({
    event,
    response,
    state,
  }: {
    event: RequestEvent;
    request: Request;
    response: Response;
    state?: State;
  }): Promise<Response> => {
    if (state?.servedFromCache) {
      const pages = await (self as unknown as WorkerClients).clients.matchAll();
      for (const page of pages) {
        page.postMessage({
          type: "milepost-network",
          ok: true,
          own: page.id === event.clientId,
          startedAt: state.startedAt,
        });
      }
    }
    return response;
  },
  cachedResponseWillBeUsed: async ({
    cachedResponse,
    state,
  }: {
    cachedResponse?: Response;
    state?: State;
  }): Promise<Response | undefined> => {
    if (!cachedResponse) return cachedResponse;
    const failed = state?.failed === true;
    if (state && !failed) state.servedFromCache = true;
    const headers = new Headers(cachedResponse.headers);
    headers.set("X-Milepost-Cached", failed ? "error" : "timeout");
    return new Response(cachedResponse.body, {
      status: cachedResponse.status,
      statusText: cachedResponse.statusText,
      headers,
    });
  },
};
