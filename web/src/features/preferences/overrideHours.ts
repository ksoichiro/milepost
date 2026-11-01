export const DEFAULT_OVERRIDE_HOURS = 8;
export const MAX_OVERRIDE_HOURS = 24;

// A whole number of hours from 1 to 24, as the server requires; null for
// anything else so the buttons stay disabled instead of sending a 422.
export function parseHours(text: string): number | null {
  if (!/^\d+$/.test(text.trim())) return null;
  const hours = Number(text);
  return hours >= 1 && hours <= MAX_OVERRIDE_HOURS ? hours : null;
}

export function hoursLabel(hours: number): string {
  return hours === 1 ? "1 hour" : `${hours} hours`;
}
