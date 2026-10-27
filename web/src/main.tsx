import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { instanceLabel, instanceTitle } from "./lib/base";
import { getPreferences } from "./lib/preferences";
import { createQueryClient } from "./lib/queryClient";
import { applyTheme } from "./lib/theme";
import { createAppRouter } from "./router";
import { followNetworkReports } from "./pwa";
import "./styles/tokens.css";
import "./styles/global.css";

const root = document.getElementById("root");
if (!root) {
  throw new Error("missing #root element");
}

// Applied before the first render so a forced theme does not flash the
// system one while React mounts.
applyTheme(getPreferences().theme);
document.title = instanceTitle(instanceLabel);

const queryClient = createQueryClient();
const router = createAppRouter(queryClient);

// Present only in secure contexts, where pwa.ts registers the worker.
if ("serviceWorker" in navigator) {
  followNetworkReports(navigator.serviceWorker, () => {
    // A burst of late answers must not keep restarting the same fetches.
    void queryClient.invalidateQueries(undefined, { cancelRefetch: false });
  });
}

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
