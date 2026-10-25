import type { PaseoStatus, Project, StatusCategory } from "../../api/types";

// Why a task cannot be started in Paseo right now, or null when it can. The
// order is the order the user can fix things in: connectivity, server setup,
// project setup, then the task itself. While the status is loading nothing
// blocks, like RefineButton; the server refuses an unavailable start anyway.
export function startBlockReason(
  status: PaseoStatus | undefined,
  project: Project,
  task: { status_category: StatusCategory },
  online: boolean,
): string | null {
  if (!online) return "You are offline";
  if (status?.available === false) return status.reason;
  if (!project.repo_path) return "Set the repository path in project settings";
  if (task.status_category === "done" || task.status_category === "canceled") {
    return "Finished tasks cannot be started";
  }
  return null;
}
