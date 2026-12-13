import { storageKey } from "./base";
import { isTaskListGroup, type TaskListGroup, type TaskListSearch } from "../features/tasks/search";

const projectKey = storageKey("milepost.lastVisited.project");
const listStatePrefix = "milepost.listState.";

// ai and q are kept only while an AI search is on screen, so that leaving the
// list and coming back shows the search with the filter it wrote.
export type ListState = { group: TaskListGroup; done: boolean; ai?: string; q?: string };

// Storage can be disabled (private mode) or full. Remembering is a
// convenience, so failures are swallowed and callers see "nothing stored".
function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // See read.
  }
}

export function rememberProject(prefix: string): void {
  write(projectKey, prefix);
}

export function forgetProject(): void {
  try {
    localStorage.removeItem(projectKey);
  } catch {
    // See read.
  }
}

export function lastProject(): string | null {
  const prefix = read(projectKey);
  return prefix === null || prefix === "" ? null : prefix;
}

export function rememberListState(prefix: string, state: ListState): void {
  write(storageKey(listStatePrefix + prefix), JSON.stringify(state));
}

// Partial because each field is applied only when the URL does not specify
// it, and a value from an older version may be missing or invalid.
export function listState(prefix: string): Partial<ListState> {
  const raw = read(storageKey(listStatePrefix + prefix));
  if (raw === null) return {};
  let stored: unknown;
  try {
    stored = JSON.parse(raw);
  } catch {
    return {};
  }
  if (typeof stored !== "object" || stored === null) return {};
  const fields = stored as Record<string, unknown>;
  const state: Partial<ListState> = {};
  if (isTaskListGroup(fields.group)) state.group = fields.group;
  if (typeof fields.done === "boolean") state.done = fields.done;
  if (typeof fields.ai === "string" && fields.ai !== "") {
    state.ai = fields.ai;
    state.q = typeof fields.q === "string" ? fields.q : "";
  }
  return state;
}

// Fills group and done from the remembered state where the raw URL search
// (searchStr, before validation fills defaults) leaves them out, and the AI
// search with its filter when the URL names neither. Returns null when that
// changes nothing, so the caller knows not to redirect.
export function withRememberedListState(
  prefix: string,
  search: TaskListSearch,
  searchStr: string,
): TaskListSearch | null {
  const present = new URLSearchParams(searchStr);
  const remembered = listState(prefix);
  const filled = { ...search };
  if (!present.has("group") && remembered.group !== undefined) filled.group = remembered.group;
  if (!present.has("done") && remembered.done !== undefined) filled.done = remembered.done;
  if (!present.has("ai") && !present.has("q") && remembered.ai !== undefined) {
    filled.ai = remembered.ai;
    filled.q = remembered.q ?? "";
  }
  return filled.group === search.group &&
    filled.done === search.done &&
    filled.ai === search.ai &&
    filled.q === search.q
    ? null
    : filled;
}
