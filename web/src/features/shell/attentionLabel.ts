// Appends the count of sessions that wait for the owner to a tooltip label.
export function attentionLabel(label: string, count: number, what = "Needs you"): string {
  return count === 0 ? label : `${label} (${what}: ${count})`;
}

// Tooltip label with both counts, leaving out the one that is 0.
export function sessionsLabel(label: string, needsYou: number, working: number): string {
  const parts = [
    needsYou > 0 ? `Needs you: ${needsYou}` : "",
    working > 0 ? `Working: ${working}` : "",
  ].filter(Boolean);
  return parts.length === 0 ? label : `${label} (${parts.join(", ")})`;
}
