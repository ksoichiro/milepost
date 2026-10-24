export type Richness = 0 | 1 | 2 | 3;

// A stand-in for a future readiness label from the server: how much a task
// says, measured by its trimmed body length. Kept in one place so that the
// heuristic can be swapped for a server field without touching the row.
export function richness(body: string | null | undefined): Richness {
  const length = bodyLength(body);
  if (length === 0) return 0;
  if (length < 80) return 1;
  if (length < 400) return 2;
  return 3;
}

export function bodyLength(body: string | null | undefined): number {
  return body?.trim().length ?? 0;
}
