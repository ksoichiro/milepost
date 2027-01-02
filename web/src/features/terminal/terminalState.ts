import { useSyncExternalStore } from "react";
import type { Terminal } from "../../api/types";

// Where a shell starts: the worktree of an agent session or the repository of
// a project.
export type TerminalPlace = { sessionId: string } | { project: string };

type State = { open: boolean; place: TerminalPlace | undefined; request: number };

// Outside React and apart from the panel, which is loaded on first use: the
// buttons that open it are all over the shell.
let state: State = { open: false, place: undefined, request: 0 };
let pending: TerminalPlace | undefined;
const listeners = new Set<() => void>();

function set(next: Partial<State>) {
  state = { ...state, ...next };
  for (const listener of listeners) listener();
}

export function samePlace(a: TerminalPlace | undefined, b: TerminalPlace): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

export function placeOf(terminal: Terminal): TerminalPlace {
  return terminal.session_id !== undefined && terminal.session_id !== ""
    ? { sessionId: terminal.session_id }
    : { project: terminal.project };
}

// Shows the terminal of a place. The same button again puts it away.
export function openTerminal(place: TerminalPlace): void {
  if (state.open && samePlace(state.place, place)) {
    hideTerminals();
    return;
  }
  pending = place;
  set({ open: true, place, request: state.request + 1 });
}

export function hideTerminals(): void {
  pending = undefined;
  set({ open: false });
}

// The panel shows a terminal of this place now.
export function showsPlace(place: TerminalPlace): void {
  if (!samePlace(state.place, place)) set({ place });
}

// The place asked for, once: a panel that mounts again must not open another
// shell for a request that was served.
export function takeTerminalRequest(): TerminalPlace | undefined {
  const place = pending;
  pending = undefined;
  return place;
}

export function useTerminalState(): State {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => state,
  );
}
