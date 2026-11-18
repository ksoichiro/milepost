import type { MoveChange, TaskDetail } from "../../api/types";

// What ties a task to its project's repository. The server refuses such a
// move too; saying so up front spares a round trip. A parent, children and
// links may cross projects, so the move keeps them.
export function moveBlocker(task: TaskDetail): string | null {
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
