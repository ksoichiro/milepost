import type { StatusCategory } from "../../api/types";

type Item = { display_id: string; status_category: StatusCategory };

export type BulkStartPlan<T extends Item> = {
  // The first tasks in list order, as many as there are free slots.
  start: T[];
  // The rest: no slot is free for them.
  left: T[];
  // How many of the tasks to start are waiting on someone else.
  waiting: number;
};

// "At most N agents working at once" is the limit, and the sessions starting or
// running now take slots. A manual start has no limit of its own, so this is
// advisory: sessions that start in between may go over it.
export function freeSlots(status: { working: number; max_working: number } | undefined): number {
  return status === undefined ? 0 : Math.max(0, status.max_working - status.working);
}

export function planBulkStart<T extends Item>(tasks: T[], free: number): BulkStartPlan<T> {
  const start = tasks.slice(0, Math.max(0, free));
  return {
    start,
    left: tasks.slice(start.length),
    waiting: start.filter((task) => task.status_category === "waiting").length,
  };
}

export function failedMessage(failed: string[], total: number): string {
  return `Could not start ${failed.length} of ${total} tasks: ${failed.join(", ")}`;
}

// Auto start picks a task up later only in some cases (a todo status, a project
// with auto start on, inside a window), so this does not promise it.
export function leftOutMessage(ids: string[]): string {
  return `Not started, no free slot: ${ids.join(", ")}`;
}
