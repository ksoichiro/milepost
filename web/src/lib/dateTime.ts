// Built by hand instead of toLocaleString because a locale such as ja renders
// the month as a name ("11月3日") inside an otherwise English UI.
export function formatDateTime(at: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${at.getMonth() + 1}/${at.getDate()} ${pad(at.getHours())}:${pad(at.getMinutes())}`;
}
