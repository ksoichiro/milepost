import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";
import { useEffect } from "react";
import { projectsQueryOptions } from "../api/queries";
import { forgetProject, lastProject, rememberProject } from "../lib/lastVisited";

export const Route = createFileRoute("/p/$prefix")({
  // A remembered or bookmarked project may have been deleted or renamed.
  // Without this, "/" would keep sending the user back to it.
  loader: async ({ context, params }) => {
    let projects;
    try {
      projects = await context.queryClient.ensureQueryData(projectsQueryOptions);
    } catch {
      // A 401 or an unreachable server says nothing about the prefix; the
      // screens handle those through their own queries.
      return;
    }
    const prefix = params.prefix.toUpperCase();
    if (projects.some((project) => project.prefix.toUpperCase() === prefix)) return;
    if (lastProject()?.toUpperCase() === prefix) forgetProject();
    throw redirect({ to: "/", replace: true });
  },
  component: ProjectLayout,
});

function ProjectLayout() {
  const { prefix } = Route.useParams();

  useEffect(() => {
    rememberProject(prefix);
  }, [prefix]);

  return <Outlet />;
}
