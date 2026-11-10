import type { MoveChange, TaskDetail } from "../../api/types";

// What ties a task to its project's repository or task tree. The server
// refuses such a move too; saying so up front spares a round trip.
export function moveBlocker(task: TaskDetail): string | null {
  if (task.parent_id != null || (task.children ?? []).length > 0) {
    return "Tasks with a parent or children cannot be moved. Detach them first.";
  }
  if ((task.related ?? []).some((r) => r.kind === "blocks" || r.kind === "blocked_by")) {
    return "Tasks with blocks links cannot be moved. Remove the links first.";
  }
  if (
    (task.agent_sessions ?? []).length > 0 ||
    (task.branches ?? []).length > 0 ||
    (task.pull_requests ?? []).length > 0
  ) {
    return "Tasks with agent sessions, branches or pull requests belong to their project's repository and cannot be moved.";
  }
  return null;
}

export function describeChanges(changes: MoveChange[]): string {
  return changes.map((c) => `${c.field}: ${c.old ?? "none"} → ${c.new ?? "none"}`).join(", ");
}
