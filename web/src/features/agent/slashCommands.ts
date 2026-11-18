import type { AgentEvent } from "../../api/types";

// The names claude offers after "/", read from the newest system/init event:
// its slash_commands (built-ins, plugin and project commands) and skills.
// A Codex session prints neither, and a session whose init is older than the
// loaded events has none yet, so the list is empty then.
export function slashCommands(events: AgentEvent[]): string[] {
  const init = events.findLast((event) => event.type === "system/init");
  const payload = init?.payload;
  if (typeof payload !== "object" || payload === null) return [];
  const names = new Set<string>();
  for (const key of ["slash_commands", "skills"] as const) {
    const list = (payload as Record<string, unknown>)[key];
    if (!Array.isArray(list)) continue;
    for (const item of list) {
      if (typeof item !== "string") continue;
      const name = item.replace(/^\//, "");
      if (name !== "") names.add(name);
    }
  }
  return [...names].sort((a, b) => a.localeCompare(b));
}

// What to offer for the text in the box: only while it is "/" and a partial
// name with no space yet. Names that start with the partial name come first.
export function matchSlash(text: string, commands: string[]): string[] {
  if (!/^\/[^\s]*$/.test(text)) return [];
  const query = text.slice(1).toLowerCase();
  const starts = commands.filter((c) => c.toLowerCase().startsWith(query));
  const inside = commands.filter(
    (c) => !c.toLowerCase().startsWith(query) && c.toLowerCase().includes(query),
  );
  return [...starts, ...inside];
}
