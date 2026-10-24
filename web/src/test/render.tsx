import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";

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

// The route option is accepted now so call sites stay stable once the router
// is added to the providers.
export function renderWithProviders(ui: ReactNode, options: { route?: string } = {}) {
  void options.route;
  const queryClient = createTestQueryClient();
  return { queryClient, ...render(ui, { wrapper: createWrapper(queryClient) }) };
}
