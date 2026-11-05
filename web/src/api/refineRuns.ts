// Display IDs of refine runs started from this tab. Only these raise a
// completion toast: a run started elsewhere would otherwise interrupt work
// here. Every run, wherever it started, is announced by the server's Web Push
// instead. Kept in the api layer so a mutation can record a start without
// reaching into the features layer, which reads the set to raise the toast.
const tracked = new Set<string>();

const key = (id: string) => id.toUpperCase();

export function trackStarted(id: string): void {
  tracked.add(key(id));
}

export function trackedRuns(): string[] {
  return [...tracked];
}

// True when the ID was tracked, so only one caller settles a run.
export function untrackRun(id: string): boolean {
  return tracked.delete(key(id));
}
