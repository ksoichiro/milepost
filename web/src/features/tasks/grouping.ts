import type { Milestone, Status, Task } from "../../api/types";
import type { TaskListGroup } from "./search";

export type GroupMode = TaskListGroup;

// field holds the value a task created in this group starts with. The create
// API takes names, so statuses and milestones are named rather than given by
// id; null means "none".
export type Group = {
  key: string;
  label: string;
  field: { priority?: string | null; status?: string; milestone?: string | null };
  tasks: Task[];
};

type Lookups = {
  statuses: Pick<Status, "id" | "name" | "rank">[];
  milestones: Pick<Milestone, "id" | "name" | "rank" | "completed_at">[];
};

type Options = { showDone: boolean; selectedId: string | null };

const priorities = ["P0", "P1", "P2", "P3"] as const;
const noneKey = "none";

export function isFinished(task: Pick<Task, "status_category">): boolean {
  return task.status_category === "done" || task.status_category === "canceled";
}

// Ranks are fractional-index keys, which order by plain code unit comparison;
// localeCompare would reorder them by collation rules.
function compareRank(a: { rank: string }, b: { rank: string }): number {
  if (a.rank < b.rank) return -1;
  if (a.rank > b.rank) return 1;
  return 0;
}

function orderWithinGroup(tasks: Task[]): Task[] {
  const sorted = [...tasks].sort(compareRank);
  return [...sorted.filter((task) => !isFinished(task)), ...sorted.filter(isFinished)];
}

function bucket(tasks: Task[], keyOf: (task: Task) => string): Map<string, Task[]> {
  const buckets = new Map<string, Task[]>();
  for (const task of tasks) {
    const key = keyOf(task);
    const list = buckets.get(key);
    if (list) list.push(task);
    else buckets.set(key, [task]);
  }
  return buckets;
}

export function groupTasks(
  tasks: Task[],
  mode: GroupMode,
  lookups: Lookups,
  opts: Options,
): Group[] {
  // The server already leaves finished tasks out unless asked, but the cache
  // can hold one that was just finished in place (an optimistic update); it
  // leaves the list the way a refetch would drop it.
  const visible = opts.showDone ? tasks : tasks.filter((task) => !isFinished(task));
  const selected = tasks.find((task) => task.id === opts.selectedId);

  if (mode === "priority") {
    const buckets = bucket(visible, (task) => task.priority ?? noneKey);
    const selectedKey = selected ? (selected.priority ?? noneKey) : null;
    const groups: Group[] = [...priorities, noneKey].map((key) => ({
      key,
      label: key === noneKey ? "No priority" : key,
      field: { priority: key === noneKey ? null : key },
      tasks: orderWithinGroup(buckets.get(key) ?? []),
    }));
    const shown = groups.filter((group) => group.tasks.length > 0 || group.key === selectedKey);
    return [...shown, ...strays(buckets, groups, (task) => task.priority ?? "", "priority")];
  }

  if (mode === "status") {
    const buckets = bucket(visible, (task) => task.status_id);
    // Every status is a group, even an empty one, so that it can be targeted.
    const groups: Group[] = [...lookups.statuses].sort(compareRank).map((status) => ({
      key: status.id,
      label: status.name,
      field: { status: status.name },
      tasks: orderWithinGroup(buckets.get(status.id) ?? []),
    }));
    return [...groups, ...strays(buckets, groups, (task) => task.status_name, "status")];
  }

  const buckets = bucket(visible, (task) => task.milestone_id ?? noneKey);
  const groups: Group[] = [...lookups.milestones].sort(compareRank).flatMap((milestone) => {
    const list = orderWithinGroup(buckets.get(milestone.id) ?? []);
    // A completed milestone that still holds open work stays visible: hiding
    // it would hide those open tasks.
    if (milestone.completed_at !== null && !opts.showDone && list.length === 0) return [];
    return [
      {
        key: milestone.id,
        label: milestone.name,
        field: { milestone: milestone.name },
        tasks: list,
      },
    ];
  });
  const none: Group = {
    key: noneKey,
    label: "No milestone",
    field: { milestone: null },
    tasks: orderWithinGroup(buckets.get(noneKey) ?? []),
  };
  return [
    ...groups,
    ...strays(buckets, [...groups, none], (task) => task.milestone_name ?? "", "milestone"),
    none,
  ];
}

// Tasks whose status or milestone is missing from the (possibly stale)
// lookups, or whose priority is outside P0 to P3, still need a row, so they
// get a group of their own at the end.
function strays(
  buckets: Map<string, Task[]>,
  known: Group[],
  nameOf: (task: Task) => string,
  field: "status" | "milestone" | "priority",
): Group[] {
  const knownKeys = new Set(known.map((group) => group.key));
  return [...buckets.entries()]
    .filter(([key]) => !knownKeys.has(key))
    .map(([key, list]) => {
      const name = nameOf(list[0] as Task);
      return { key, label: name, field: { [field]: name }, tasks: orderWithinGroup(list) };
    });
}

export function flatten(groups: Group[]): Task[] {
  return groups.flatMap((group) => group.tasks);
}
