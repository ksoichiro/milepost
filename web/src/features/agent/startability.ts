import type { StatusCategory } from "../../api/types";
import { isFull, type RunnerSlots } from "../runners/capacity";
import { runnerLabel } from "../runners/runnerText";

export const WAITING_START_CONFIRM =
  "This task is waiting on someone else. Start it anyway? It moves to in progress.";

// A waiting task is blocked on someone outside, so starting one is likely a
// slip. The server moves it to in progress on start, which records that the
// wait is over. Returns whether to go on.
export function confirmStart(task: { status_category: StatusCategory }): boolean {
  return task.status_category !== "waiting" || window.confirm(WAITING_START_CONFIRM);
}

// Says that a runner is at its limit, or null while it has room.
export function fullRunnerNotice(slots: RunnerSlots | undefined): string | null {
  if (!isFull(slots)) return null;
  return `${runnerLabel(slots.name)} is at its limit: ${slots.working} of ${slots.max} agents are working.`;
}

// The limit of a runner binds automatic starts only. The owner may go over it,
// but not by accident. Returns whether to go on.
export function confirmFullRunner(slots: RunnerSlots | undefined): boolean {
  const notice = fullRunnerNotice(slots);
  return notice === null || window.confirm(`${notice} Start one more anyway?`);
}
