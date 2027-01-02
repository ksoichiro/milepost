import type { AgentChange } from "../../api/types";

const words: Record<string, string> = {
  A: "Added",
  M: "Modified",
  D: "Deleted",
  R: "Renamed",
  "?": "Added, not committed",
};

export function statusText(status: string): string {
  return words[status] ?? "Not changed";
}

// Added and deleted lines over all files, or null when no file has a count (an
// older runner sends none).
export function totals(changes: AgentChange[]): { additions: number; deletions: number } | null {
  const counted = changes.filter((c) => c.additions !== undefined || c.deletions !== undefined);
  if (counted.length === 0) return null;
  return {
    additions: counted.reduce((sum, c) => sum + (c.additions ?? 0), 0),
    deletions: counted.reduce((sum, c) => sum + (c.deletions ?? 0), 0),
  };
}
