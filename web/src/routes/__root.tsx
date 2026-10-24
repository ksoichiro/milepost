import { createRootRouteWithContext } from "@tanstack/react-router";
import { AppLayout } from "../features/shell/AppLayout";
import type { RouterContext } from "../router";

export const Route = createRootRouteWithContext<RouterContext>()({
  component: AppLayout,
});
