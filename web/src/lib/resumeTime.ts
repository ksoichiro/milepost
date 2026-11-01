const minute = 60_000;

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

// hourCycle h23 because hour12:false renders midnight as 24:00 in some locales.
function clock(at: Date): string {
  return at.toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
}

// The browser's zone, with the date only when it is not today.
export function formatResumeTime(at: Date, now: Date): string {
  if (sameDay(at, now)) return clock(at);
  const date = at.toLocaleDateString(undefined, { month: "numeric", day: "numeric" });
  return `${date} ${clock(at)}`;
}

export function formatUntil(at: Date, now: Date): string {
  const minutes = Math.floor((at.getTime() - now.getTime()) / minute);
  if (minutes < 1) return "less than a minute";
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  if (hours === 0) return `${rest} min`;
  return rest === 0 ? `${hours} h` : `${hours} h ${rest} min`;
}
