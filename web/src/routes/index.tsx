import { createFileRoute, Navigate, redirect } from "@tanstack/react-router";
import { projectsQueryOptions, useProjects } from "../api/queries";
import { NewProjectDialog } from "../features/shell/NewProjectDialog";
import { lastProject } from "../lib/lastVisited";

export const Route = createFileRoute("/")({
  loader: async ({ context }) => {
    const remembered = lastProject();
    if (remembered !== null) {
      throw redirect({ to: "/p/$prefix", params: { prefix: remembered }, replace: true });
    }
    let projects;
    try {
      projects = await context.queryClient.ensureQueryData(projectsQueryOptions);
    } catch {
      // A 401 or an unreachable server. The component retries through the
      // query (the token prompt invalidates it) instead of an error screen.
      return;
    }
    const first = projects.find((project) => project.archived_at === null);
    if (first) {
      throw redirect({ to: "/p/$prefix", params: { prefix: first.prefix }, replace: true });
    }
  },
  component: Home,
});

function Home() {
  const { data, isSuccess } = useProjects();
  const first = data?.find((project) => project.archived_at === null);
  if (first) {
    return <Navigate to="/p/$prefix" params={{ prefix: first.prefix }} replace />;
  }
  return <NewProjectDialog open={isSuccess} />;
}
