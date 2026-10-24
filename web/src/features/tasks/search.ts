import type { SearchSchemaInput } from "@tanstack/react-router";

export const taskListGroups = ["priority", "status", "milestone"] as const;

export type TaskListGroup = (typeof taskListGroups)[number];

export type TaskListSearch = {
  group: TaskListGroup;
  q: string;
  done: boolean;
};

export const taskListSearchDefaults: TaskListSearch = {
  group: "priority",
  q: "",
  done: false,
};

export function isTaskListGroup(value: unknown): value is TaskListGroup {
  return typeof value === "string" && (taskListGroups as readonly string[]).includes(value);
}

// The spec writes the flag as done=1; the router's own serializer writes
// booleans as true, so both spellings are accepted.
function parseDone(value: unknown): boolean {
  return value === true || value === 1 || value === "1" || value === "true";
}

// Every field is optional on the way in so that links can omit the search
// entirely; SearchSchemaInput tells the router to type links by this input
// rather than by the output. Anything malformed (a hand-edited URL) falls back
// to the default instead of failing the route.
export function validateTaskListSearch(
  search: { group?: unknown; q?: unknown; done?: unknown } & SearchSchemaInput,
): TaskListSearch {
  return {
    group: isTaskListGroup(search.group) ? search.group : taskListSearchDefaults.group,
    q: typeof search.q === "string" ? search.q : taskListSearchDefaults.q,
    done: parseDone(search.done),
  };
}
