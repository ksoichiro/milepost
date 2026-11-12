import type { TaskDetail } from "../../api/types";

type Refinement = NonNullable<TaskDetail["refinements"]>[number];

// The refinement whose review the owner still owes: the newest succeeded one,
// and only if it was applied (by the server or by a manual Apply) and not yet
// marked reviewed. Newest-only so an older unreviewed run does not resurface after a
// later one was handled.
export function reviewPendingRefinement(task: TaskDetail): Refinement | undefined {
  const succeeded = (task.refinements ?? []).filter((r) => r.state === "succeeded");
  let newest: Refinement | undefined;
  for (const r of succeeded) {
    if (
      newest === undefined ||
      r.started_at > newest.started_at ||
      (r.started_at === newest.started_at && r.id > newest.id)
    ) {
      newest = r;
    }
  }
  return newest !== undefined && newest.applied_at !== null && newest.reviewed_at === null
    ? newest
    : undefined;
}
