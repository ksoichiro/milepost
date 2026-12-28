import type { Project } from "../api/types";

// Where agents find the repository of a project: the path on the server, then
// the checkouts on its Remote Runners. Empty when it has none. Which of them a
// session uses is decided when it starts.
export function repoPathText(project: Pick<Project, "repo_path" | "runner_paths">): string {
  return [
    ...(project.repo_path ? [project.repo_path] : []),
    ...(project.runner_paths ?? []).map((path) => `${path.runner}: ${path.repo_path}`),
  ].join(" or ");
}
