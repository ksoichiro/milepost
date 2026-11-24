// Appends the count of sessions that wait for the owner to a tooltip label.
export function attentionLabel(label: string, count: number, what = "Needs you"): string {
  return count === 0 ? label : `${label} (${what}: ${count})`;
}
