import { useSyncExternalStore } from "react";

let open = false;
// What the input starts with when the palette opens: "" searches tasks, the
// command prefix lists commands only.
let initialText = "";
const listeners = new Set<() => void>();

// Typed first, it turns the input from task search into command search.
export const commandPrefix = ">";

function set(next: boolean) {
  if (open === next) return;
  open = next;
  for (const listener of listeners) listener();
}

// Takes no argument on purpose: it is passed straight to onClick handlers.
export function openPalette(): void {
  initialText = "";
  set(true);
}

export function openCommandPalette(): void {
  initialText = commandPrefix;
  set(true);
}

export function paletteInitialText(): string {
  return initialText;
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
