import type { Task, UpdateTaskInput } from "../api/types";

export type DiffRow = {
  field: string;
  mine: string;
  server: string;
  // Whether the server already holds the value the edit wanted.
  same: boolean;
};

const empty = "(none)";

function text(value: string | null | undefined): string {
  return value === null || value === undefined || value === "" ? empty : value;
}

function same(a: string, b: string): boolean {
  return a.toLowerCase() === b.toLowerCase();
}

// The fields an edit touched, the owner's value beside the server's current
// one. Fields the table cannot compare (position, images) are left out.
export function diffRows(patch: UpdateTaskInput, server: Task): DiffRow[] {
  const rows: DiffRow[] = [];
  const add = (field: string, mine: string, theirs: string, exact = false) =>
    rows.push({ field, mine, server: theirs, same: exact ? mine === theirs : same(mine, theirs) });

  if (patch.title !== undefined) add("Title", patch.title.trim(), server.title, true);
  if (patch.body !== undefined) add("Body", text(patch.body), text(server.body), true);
  if (patch.clear_body) add("Body", empty, text(server.body), true);
  if (patch.summary !== undefined)
    add("Summary", text(patch.summary.trim()), text(server.summary), true);
  if (patch.status !== undefined) add("Status", patch.status, server.status_name);
  if (patch.type !== undefined) add("Type", patch.type, server.type_name);
  if (patch.priority !== undefined) add("Priority", patch.priority, text(server.priority));
  if (patch.clear_priority) add("Priority", empty, text(server.priority));
  if (patch.milestone !== undefined) add("Milestone", patch.milestone, text(server.milestone_name));
  if (patch.clear_milestone) add("Milestone", empty, text(server.milestone_name));
  if (patch.parent !== undefined) add("Parent", patch.parent, text(server.parent_display_id));
  if (patch.clear_parent) add("Parent", empty, text(server.parent_display_id));
  if (patch.labels != null) {
    const names = (list: string[]) =>
      list.length === 0 ? empty : [...list].sort((a, b) => a.localeCompare(b)).join(", ");
    add("Labels", names(patch.labels), names((server.labels ?? []).map((label) => label.name)));
  }
  return rows;
}

// True when the server already has everything the edit wanted, so the edit
// can be dropped: it was applied and only the answer was lost. An edit with a
// part the table cannot compare is never counted as applied.
export function alreadyApplied(patch: UpdateTaskInput, server: Task): boolean {
  if (
    patch.after !== undefined ||
    patch.before !== undefined ||
    patch.position !== undefined ||
    patch.image_ids != null
  ) {
    return false;
  }
  const rows = diffRows(patch, server);
  return rows.length > 0 && rows.every((row) => row.same);
}
