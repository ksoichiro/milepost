import { useSyncExternalStore } from "react";

export type FontSlot = "sans" | "mono";
export type FontStatus = "idle" | "loading" | "loaded" | "error";

const statuses: Record<FontSlot, FontStatus> = { sans: "idle", mono: "idle" };
const listeners = new Set<() => void>();

export function setFontStatus(slot: FontSlot, status: FontStatus): void {
  if (statuses[slot] === status) return;
  statuses[slot] = status;
  for (const listener of listeners) listener();
}

export function getFontStatus(slot: FontSlot): FontStatus {
  return statuses[slot];
}

export function subscribeFontStatus(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function useFontStatus(slot: FontSlot): FontStatus {
  return useSyncExternalStore(subscribeFontStatus, () => getFontStatus(slot));
}

export function resetFontStatus(): void {
  setFontStatus("sans", "idle");
  setFontStatus("mono", "idle");
}
