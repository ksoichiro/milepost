import type { Task, UpdateTaskInput } from "../../api/types";

export type UndoPlan = { message: string; patch: UpdateTaskInput };

const same = (a: string | null | undefined, b: string | null | undefined) =>
  (a ?? "").toLowerCase() === (b ?? "").toLowerCase();

// What puts the task back after the patch: only priority, status, type,
// milestone, labels and parent are undone, and only those the patch really
// changes. Position (before, after) is deliberately left to the server's rule
// for a changed field, because the old neighbors may have moved by the time Undo is
// pressed. null means nothing visible changes, so there is nothing to undo.
export function planUndo(task: Task, patch: UpdateTaskInput): UndoPlan | null {
  const back: UpdateTaskInput = {};
  const parts: string[] = [];
  const show = (value: string | null | undefined) => value ?? "none";

  const priority = patch.clear_priority ? null : patch.priority;
  if (priority !== undefined && !same(priority, task.priority)) {
    if (task.priority == null) back.clear_priority = true;
    else back.priority = task.priority;
    parts.push(`priority ${show(task.priority)} → ${show(priority)}`);
  }
  if (patch.status !== undefined && !same(patch.status, task.status_name)) {
    back.status = task.status_name;
    parts.push(`status ${task.status_name} → ${patch.status}`);
  }
  if (patch.type !== undefined && !same(patch.type, task.type_name)) {
    back.type = task.type_name;
    parts.push(`type ${task.type_name} → ${patch.type}`);
  }
  const milestone = patch.clear_milestone ? null : patch.milestone;
  if (milestone !== undefined && !same(milestone, task.milestone_name)) {
    if (task.milestone_name == null) back.clear_milestone = true;
    else back.milestone = task.milestone_name;
    parts.push(`milestone ${show(task.milestone_name)} → ${show(milestone)}`);
  }
  if (patch.labels != null) {
    const before = (task.labels ?? []).map((label) => label.name);
    const key = (names: string[]) =>
      names
        .map((n) => n.toLowerCase())
        .sort()
        .join("\n");
    if (key(patch.labels) !== key(before)) {
      // Labels are replaced as a whole, so the old list puts them back.
      back.labels = before;
      parts.push(`labels ${before.join(", ") || "none"} → ${patch.labels.join(", ") || "none"}`);
    }
  }
  const parent = patch.clear_parent ? null : patch.parent;
  if (parent !== undefined && !same(parent, task.parent_display_id)) {
    if (task.parent_display_id == null) back.clear_parent = true;
    else back.parent = task.parent_display_id;
    parts.push(`parent ${show(task.parent_display_id)} → ${show(parent)}`);
  }
  if (parts.length === 0) return null;
  return { message: `${task.display_id}: ${parts.join(", ")}`, patch: back };
}
