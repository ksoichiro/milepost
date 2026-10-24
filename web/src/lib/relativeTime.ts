const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;

// Coarse on purpose: the absolute time is always in the title attribute.
export function relativeTime(iso: string, now: Date = new Date()): string {
  const then = new Date(iso);
  const age = now.getTime() - then.getTime();
  if (age < minute) return "just now";
  if (age < hour) return `${Math.floor(age / minute)}m ago`;
  if (age < day) return `${Math.floor(age / hour)}h ago`;
  if (age < 30 * day) return `${Math.floor(age / day)}d ago`;
  return then.toISOString().slice(0, 10);
}
