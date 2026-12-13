import { useCallback, useState } from "react";
import { storageKey } from "./base";

// Unsent text of the comment box, the agent message box and the new-chat form,
// kept in localStorage so it survives switching screens and reloading. A draft
// has no expiry: it lives until it is sent or emptied, and a blank draft is
// removed rather than stored, so only text someone wrote takes space.
export type DraftKind = "comment" | "message" | "chat";

function key(kind: DraftKind, id: string): string {
  return storageKey(`milepost.draft.${kind}.${id}`);
}

// Storage can be disabled (private mode) or full. A draft is a convenience, so
// failures are swallowed and callers see "no draft".
export function readDraft(kind: DraftKind, id: string): string {
  try {
    return localStorage.getItem(key(kind, id)) ?? "";
  } catch {
    return "";
  }
}

export function writeDraft(kind: DraftKind, id: string, text: string): void {
  try {
    if (text.trim() === "") localStorage.removeItem(key(kind, id));
    else localStorage.setItem(key(kind, id), text);
  } catch {
    // See readDraft.
  }
}

export function clearDraft(kind: DraftKind, id: string): void {
  writeDraft(kind, id, "");
}

// Like useState for the text of one box, but the value is restored from and
// saved to the draft of (kind, id). When id changes without a remount the
// draft of the new id is loaded. The third value drops the draft after a send.
export function useDraft(
  kind: DraftKind,
  id: string,
): [string, (text: string) => void, () => void] {
  const [state, setState] = useState(() => ({ id, text: readDraft(kind, id) }));
  let current = state;
  if (state.id !== id) {
    current = { id, text: readDraft(kind, id) };
    setState(current);
  }
  const setText = useCallback(
    (text: string) => {
      writeDraft(kind, id, text);
      setState({ id, text });
    },
    [kind, id],
  );
  const clear = useCallback(() => setText(""), [setText]);
  return [current.text, setText, clear];
}
