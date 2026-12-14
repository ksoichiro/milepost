import createClient, { type Middleware } from "openapi-fetch";
import { basePath } from "../lib/base";
import { markNetworkError, markNetworkOk } from "../lib/online";
import { getPreferences } from "../lib/preferences";
import type { paths } from "./schema";

// Set by the service worker on responses it served from its cache.
const cachedHeader = "X-Milepost-Cached";

export class ApiError extends Error {
  readonly status: number;
  readonly detail: string;
  // Set when a finish merged some pull requests before it failed.
  readonly merged?: string[];

  constructor(status: number, detail: string, merged?: string[]) {
    super(detail);
    this.name = "ApiError";
    this.status = status;
    this.detail = detail;
    if (merged !== undefined) this.merged = merged;
  }
}

// The shell listens here for "authRequired" and asks for a token. An event
// target, not React state, because the client runs outside any component.
export const authEvents = new EventTarget();

async function toApiError(response: Response): Promise<ApiError> {
  let detail = "";
  let merged: string[] | undefined;
  try {
    const problem: unknown = JSON.parse(await response.clone().text());
    if (typeof problem === "object" && problem !== null) {
      const {
        detail: problemDetail,
        title,
        merged: problemMerged,
      } = problem as { detail?: unknown; title?: unknown; merged?: unknown };
      if (Array.isArray(problemMerged) && problemMerged.length > 0) {
        merged = problemMerged.filter((url): url is string => typeof url === "string");
      }
      if (typeof problemDetail === "string" && problemDetail !== "") detail = problemDetail;
      else if (typeof title === "string") detail = title;
    }
  } catch {
    // Not problem JSON (a proxy error page, say); the status text has to do.
  }
  return new ApiError(
    response.status,
    detail || response.statusText || `HTTP ${response.status}`,
    merged,
  );
}

const milepostMiddleware: Middleware = {
  onRequest({ request }) {
    const { actor, token } = getPreferences();
    if (request.method !== "GET" && request.method !== "HEAD") {
      request.headers.set("X-Milepost-Actor", actor);
    }
    if (token) {
      request.headers.set("Authorization", `Bearer ${token}`);
    }
    return request;
  },
  async onResponse({ response }) {
    if (response.ok) {
      // The service worker marks the responses it answered from its cache
      // with the reason (see src/sw/apiFallback.ts). Only a fresh answer
      // proves the server is reachable. A fallback after a timeout proves
      // nothing either way; the worker reports the late answer to pwa.ts.
      // Any other value, including "1" from a worker of an older build,
      // means the network failed.
      const cached = response.headers.get(cachedHeader);
      if (cached === null) markNetworkOk();
      else if (cached !== "timeout") markNetworkError();
      return undefined;
    }
    const error = await toApiError(response);
    // One event per failed response and no retry here: the prompt saves a
    // token and invalidates queries, and a wrong token simply fails again.
    if (response.status === 401) {
      authEvents.dispatchEvent(new Event("authRequired"));
    }
    throw error;
  },
};

export const api = createClient<paths>({
  // Same origin as the page, under the server's base path. Resolved to an absolute URL because Request
  // outside a browser (the test runner) rejects relative URLs.
  baseUrl: new URL(basePath, window.location.href).href,
  // Looked up per call so that fetch interceptors installed after this module
  // loads (MSW in tests) still see the requests.
  fetch: (request) => globalThis.fetch(request),
});

api.use(milepostMiddleware);

// Every non-2xx response already threw ApiError in the middleware; this only
// narrows the openapi-fetch result type for callers.
export function expectData<T>(result: { data?: T; response: Response }): T {
  if (result.data === undefined) {
    throw new ApiError(result.response.status, "empty response body");
  }
  return result.data;
}
