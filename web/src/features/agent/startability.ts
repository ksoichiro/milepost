import type { StatusCategory } from "../../api/types";

export const WAITING_START_CONFIRM =
  "This task is waiting on someone else. Start it anyway? It moves to in progress.";

// A waiting task is blocked on someone outside, so starting one is likely a
// slip. The server moves it to in progress on start, which records that the
// wait is over. Returns whether to go on.
export function confirmStart(task: { status_category: StatusCategory }): boolean {
  return task.status_category !== "waiting" || window.confirm(WAITING_START_CONFIRM);
}
