import type { MoveInput, Task, UpdateTaskInput } from "../../api/types";
import type { Side } from "../../components/dnd/side";
import { isFinished, type Group } from "./grouping";

export { sideOf, type Side } from "../../components/dnd/side";

export type DropTarget =
  { kind: "row"; taskId: string; side: Side } | { kind: "group"; groupKey: string };

export type DropRequest =
  | { kind: "move"; id: string; move: MoveInput }
  | { kind: "patch"; id: string; patch: UpdateTaskInput }
  | null;

// The patch that puts a task into the group. null means "none", which the
// update API spells as a clear_* flag.
export function groupPatch(group: Group): UpdateTaskInput {
  const { priority, status, milestone } = group.field;
  const patch: UpdateTaskInput = {};
  if (priority === null) patch.clear_priority = true;
  else if (priority !== undefined) patch.priority = priority;
  if (status !== undefined) patch.status = status;
  if (milestone === null) patch.clear_milestone = true;
  else if (milestone !== undefined) patch.milestone = milestone;
  return patch;
}

function locate(groups: Group[], taskId: string): { group: Group; task: Task } | null {
  for (const group of groups) {
    const task = group.tasks.find((candidate) => candidate.id === taskId);
    if (task) return { group, task };
  }
  return null;
}

// draggedId and a row target's taskId are Task.id; the result speaks display
// IDs, which is what the mutations and the API take. null means nothing to do.
export function planDrop(groups: Group[], draggedId: string, target: DropTarget): DropRequest {
  const dragged = locate(groups, draggedId);
  if (!dragged) return null;
  const id = dragged.task.display_id;
  const finished = isFinished(dragged.task);

  if (target.kind === "group") {
    const group = groups.find((candidate) => candidate.key === target.groupKey);
    if (!group || group === dragged.group) return null;
    const patch = groupPatch(group);
    // A priority change is placed by the server at the end of the new group,
    // so the header drop sends the field only.
    if (group.field.priority !== undefined) return { kind: "patch", id, patch };
    // Finished tasks sort after open ones, so a header drop lands before the
    // first row of the dragged task's own kind: the top of its part.
    const first = group.tasks.find((task) => isFinished(task) === finished);
    return { kind: "patch", id, patch: first ? { ...patch, before: first.display_id } : patch };
  }

  const over = locate(groups, target.taskId);
  if (!over || over.task === dragged.task) return null;
  // The list keeps finished tasks below open ones, so a drop across that
  // boundary has no meaningful position.
  if (isFinished(over.task) !== finished) return null;

  const at = over.task.display_id;
  const position = target.side === "before" ? { before: at } : { after: at };
  if (over.group !== dragged.group) {
    return { kind: "patch", id, patch: { ...groupPatch(over.group), ...position } };
  }
  const from = over.group.tasks.indexOf(dragged.task);
  const to = over.group.tasks.indexOf(over.task);
  if (from === (target.side === "before" ? to - 1 : to + 1)) return null;
  return { kind: "move", id, move: position };
}
