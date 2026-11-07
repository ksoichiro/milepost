// Appends the count of sessions that wait for the owner to a tooltip label.
export function attentionLabel(label: string, count: number): string {
  return count === 0 ? label : `${label} (Needs you: ${count})`;
}
