import { QueryCache, QueryClient } from "@tanstack/react-query";
import { ApiError } from "../api/client";
import { markNetworkError, markNetworkOk } from "./online";

// A 4xx will not change on retry, and each retried 401 would dispatch
// authRequired again. Other failures get one more try.
export function shouldRetry(failureCount: number, error: Error): boolean {
  if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false;
  return failureCount < 1;
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    queryCache: new QueryCache({
      // fetch rejects with TypeError when the request never got a response.
      onError: (error) => {
        if (error instanceof TypeError) markNetworkError();
      },
      onSuccess: () => markNetworkOk(),
    }),
    defaultOptions: {
      queries: { retry: shouldRetry },
      mutations: { retry: false },
    },
  });
}
