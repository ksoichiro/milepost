import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";
import { ApiError } from "../api/client";
import { markNetworkError } from "./online";

// A 4xx will not change on retry, and each retried 401 would dispatch
// authRequired again. Other failures get one more try.
export function shouldRetry(failureCount: number, error: Error): boolean {
  if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false;
  return failureCount < 1;
}

// fetch rejects with TypeError when the request never got a response. A
// success is not reported here: a query answered from the service worker's
// cache succeeds too, so the API client marks the network as reachable only
// for responses that came from the server.
function onError(error: Error): void {
  if (error instanceof TypeError) markNetworkError();
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    queryCache: new QueryCache({ onError }),
    mutationCache: new MutationCache({ onError }),
    defaultOptions: {
      queries: { retry: shouldRetry },
      mutations: { retry: false },
    },
  });
}
