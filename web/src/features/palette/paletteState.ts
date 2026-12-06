import { useSyncExternalStore } from "react";

let open = false;
const listeners = new Set<() => void>();

function set(next: boolean) {
  if (open === next) return;
  open = next;
  for (const listener of listeners) listener();
}

export function openPalette(): void {
  set(true);
}

export function closePalette(): void {
  set(false);
}

export function usePaletteOpen(): boolean {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => open,
  );
}

// The shortcut overlay lives beside the palette state so a palette command can
// open it without the two components knowing each other.
let overlayOpen = false;
const overlayListeners = new Set<() => void>();

export function setShortcutOverlayOpen(next: boolean): void {
  if (overlayOpen === next) return;
  overlayOpen = next;
  for (const listener of overlayListeners) listener();
}

export function useShortcutOverlayOpen(): boolean {
  return useSyncExternalStore(
    (listener) => {
      overlayListeners.add(listener);
      return () => overlayListeners.delete(listener);
    },
    () => overlayOpen,
  );
}
