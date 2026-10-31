import type { SearchSchemaInput } from "@tanstack/react-router";

export const taskListGroups = ["priority", "status", "milestone"] as const;

export type TaskListGroup = (typeof taskListGroups)[number];

export const detailTabs = ["detail", "agent"] as const;

export type DetailTab = (typeof detailTabs)[number];

export type TaskListSearch = {
  group: TaskListGroup;
  q: string;
  done: boolean;
  tab: DetailTab;
  // The agent session the Agent tab shows; omitted means the newest.
  session?: string;
};

export const taskListSearchDefaults: TaskListSearch = {
  group: "priority",
  q: "",
  done: false,
  tab: "detail",
};

export function isTaskListGroup(value: unknown): value is TaskListGroup {
  return typeof value === "string" && (taskListGroups as readonly string[]).includes(value);
}

// The spec writes the flag as done=1; the router's own serializer writes
// booleans as true, so both spellings are accepted.
function parseDone(value: unknown): boolean {
  return value === true || value === 1 || value === "1" || value === "true";
}

// The router's search parser turns ?q=42 into a number and ?q=true into a
// boolean, but both are still text the user typed into the filter.
function parseQuery(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return taskListSearchDefaults.q;
}

// Every field is optional on the way in so that links can omit the search
// entirely; SearchSchemaInput tells the router to type links by this input
// rather than by the output. Anything malformed (a hand-edited URL) falls back
// to the default instead of failing the route.
export function validateTaskListSearch(
  search: {
    group?: unknown;
    q?: unknown;
    done?: unknown;
    tab?: unknown;
    session?: unknown;
  } & SearchSchemaInput,
): TaskListSearch {
  return {
    group: isTaskListGroup(search.group) ? search.group : taskListSearchDefaults.group,
    q: parseQuery(search.q),
    done: parseDone(search.done),
    tab: search.tab === "agent" ? "agent" : taskListSearchDefaults.tab,
    ...(typeof search.session === "string" && search.session !== "" && { session: search.session }),
  };
}
