const pad = (value: number) => String(value).padStart(2, "0");

// The instant shifted by the server's offset, so its UTC getters read as the
// server's wall clock whatever zone the browser is in.
export function serverTime(iso: string, offsetMinutes: number): Date {
  return new Date(new Date(iso).getTime() + offsetMinutes * 60000);
}

export function clock(date: Date): string {
  return `${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}`;
}
