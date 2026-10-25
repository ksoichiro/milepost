import type { QueryClient } from "@tanstack/react-query";
import { createRouter, type RouterHistory } from "@tanstack/react-router";
import { basePath, routerBasepath } from "./lib/base";
import { routeTree } from "./routeTree.gen";

export type RouterContext = { queryClient: QueryClient };

export function createAppRouter(queryClient: QueryClient, history?: RouterHistory) {
  return createRouter({
    routeTree,
    basepath: routerBasepath(basePath),
    context: { queryClient },
    ...(history && { history }),
    defaultPreload: "intent",
    // The query cache decides freshness; a router-level cache on top would
    // serve loader results the query client already considers stale.
    defaultPreloadStaleTime: 0,
    scrollRestoration: true,
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
