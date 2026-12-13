import { storageKey } from "./base";

const key = storageKey("milepost.recentTasks");
export const recentTasksLimit = 5;

export type RecentTask = { displayId: string; prefix: string };

// Storage can be disabled (private mode) or full. Remembering is a
// convenience, so failures are swallowed and callers see an empty history.
export function recentTasks(): RecentTask[] {
  let stored: unknown;
  try {
    stored = JSON.parse(localStorage.getItem(key) ?? "[]");
  } catch {
    return [];
  }
  if (!Array.isArray(stored)) return [];
  const seen = new Set<string>();
  const out: RecentTask[] = [];
  for (const entry of stored as unknown[]) {
    if (typeof entry !== "object" || entry === null) continue;
    const { displayId, prefix } = entry as Record<string, unknown>;
    if (typeof displayId !== "string" || typeof prefix !== "string") continue;
    if (displayId === "" || prefix === "" || seen.has(displayId)) continue;
    seen.add(displayId);
    out.push({ displayId, prefix });
  }
  return out.slice(0, recentTasksLimit);
}

function save(list: RecentTask[]): void {
  try {
    localStorage.setItem(key, JSON.stringify(list));
  } catch {
    // See recentTasks.
  }
}

// One history across projects. An opened task moves to the front.
export function rememberTask(displayId: string, prefix: string): void {
  const rest = recentTasks().filter((entry) => entry.displayId !== displayId);
  save([{ displayId, prefix }, ...rest].slice(0, recentTasksLimit));
}

export function forgetTask(displayId: string): void {
  save(recentTasks().filter((entry) => entry.displayId !== displayId));
}
