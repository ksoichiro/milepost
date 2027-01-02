import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { createAppRouter } from "../router";
// The shell loads these two lazily. Imported here, they are transformed while
// the test file is imported and not inside a test's findBy wait (see
// autoCodeSplitting in vite.config.ts).
import "../components/ShortcutOverlay";
import "../features/palette/CommandPalette";

export function createTestQueryClient() {
  return new QueryClient({
    // Retries would turn every expected failure into a slow, delayed one, and
    // a zero gcTime keeps cached data from leaking into the next test.
    defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } },
  });
}

export function createWrapper(queryClient = createTestQueryClient()) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
  };
}

// With a route, the component is rendered inside a memory router positioned at
// that URL so links and router hooks work. The tree is a stand-in (a root that
// renders the component and a splat that matches anything), which keeps a
// component test independent of the real routes and their loaders.
export function renderWithProviders(ui: ReactNode, options: { route?: string } = {}) {
  const queryClient = createTestQueryClient();
  const wrapper = createWrapper(queryClient);
  if (options.route === undefined) {
    return { queryClient, ...render(ui, { wrapper }) };
  }
  const rootRoute = createRootRoute({ component: () => ui });
  const splat = createRoute({ getParentRoute: () => rootRoute, path: "$" });
  const router = createRouter({
    routeTree: rootRoute.addChildren([splat]),
    history: createMemoryHistory({ initialEntries: [options.route] }),
  });
  return { queryClient, router, ...render(<RouterProvider router={router} />, { wrapper }) };
}

// The whole app (real route tree, loaders, shell) at the given URL.
export function renderApp(route: string) {
  const queryClient = createTestQueryClient();
  const router = createAppRouter(queryClient, createMemoryHistory({ initialEntries: [route] }));
  return {
    queryClient,
    router,
    ...render(<RouterProvider router={router} />, { wrapper: createWrapper(queryClient) }),
  };
}
