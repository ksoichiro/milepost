import { createFileRoute, Outlet } from "@tanstack/react-router";
import { useEffect } from "react";
import { rememberProject } from "../lib/lastVisited";

export const Route = createFileRoute("/p/$prefix")({
  component: ProjectLayout,
});

function ProjectLayout() {
  const { prefix } = Route.useParams();

  useEffect(() => {
    rememberProject(prefix);
  }, [prefix]);

  return <Outlet />;
}
