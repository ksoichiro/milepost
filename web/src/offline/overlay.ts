import type { Task } from "../api/types";
import { getEntries } from "./queue";

// While a task has queued edits, a refetched row would show the server's older
// version and erase the edit from the screen (offline, the service worker
// answers with its stale cache, and the lists poll). The queued edits' view is
// applied on top of the row instead. If the task changed on the server since
// the first edit was made, the server's row is shown as is: that edit is going
// to be a conflict, and the owner decides there.
export function overlayTask<T extends Task>(task: T): T {
  const key = task.display_id.toUpperCase();
  const mine = getEntries().filter(
    (entry) =>
      entry.state === "pending" &&
      (entry.kind === "update" || entry.kind === "move") &&
      entry.taskId.toUpperCase() === key,
  );
  if (mine.length === 0) return task;
  const first = mine.find((entry) => entry.kind === "update");
  if (first?.kind === "update" && first.baseUpdatedAt !== null) {
    if (first.baseUpdatedAt !== task.updated_at) return task;
  }
  let out = task;
  for (const entry of mine) {
    if (entry.kind === "update" || entry.kind === "move") out = { ...out, ...entry.view };
  }
  return out;
}

export function overlayTasks(tasks: Task[]): Task[] {
  if (getEntries().length === 0) return tasks;
  return tasks.map(overlayTask);
}
