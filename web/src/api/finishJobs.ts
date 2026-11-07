// Finish jobs started from this tab. Only these raise the completion toast
// wherever the owner is in the app, as with refine runs (refineRuns.ts): a job
// started elsewhere is announced by the server's Web Push, and by the task
// view when that task is open. Kept in the api layer so a mutation can record
// a start without reaching into the features layer, which reads the sets.
type Tracked = { id: string; taskId: string };

let pending: Tracked[] = [];
// Never shrinks: the task view skips these, because the app-wide alert owns
// their toast even after it has settled them.
const own = new Set<string>();
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) listener();
}

export function trackFinishJob(id: string, taskId: string): void {
  own.add(id);
  if (pending.some((job) => job.id === id)) return;
  pending = [...pending, { id, taskId }];
  emit();
}

// True when the job was pending, so only one caller settles it. gaveUp is for
// a job whose state could not be read: the task view's own watch then
// announces it, so its toast does not go missing.
export function untrackFinishJob(id: string, gaveUp = false): boolean {
  if (gaveUp) own.delete(id);
  if (!pending.some((job) => job.id === id)) return false;
  pending = pending.filter((job) => job.id !== id);
  emit();
  return true;
}

export function isOwnFinishJob(id: string): boolean {
  return own.has(id);
}

export function pendingFinishJobs(): readonly Tracked[] {
  return pending;
}

export function subscribeFinishJobs(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}
