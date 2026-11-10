// The inbox leads the project list, above the other projects. The server
// already lists it first; sorting here keeps that true for any list the
// client holds (a cache from before the flag moved, say).
export function inboxFirst<T extends { inbox?: boolean }>(projects: readonly T[]): T[] {
  return [...projects].sort((a, b) => Number(b.inbox === true) - Number(a.inbox === true));
}
