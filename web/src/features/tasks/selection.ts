import { useCallback, useState } from "react";
import type { Task } from "../../api/types";

// The list and the detail are separate routes that each render the list, so
// moving between them remounts it. The selection is kept per router (one per
// app, a fresh one per test) and project so that it survives that.
const remembered = new WeakMap<object, Map<string, string>>();

export function rememberSelection(owner: object, prefix: string, id: string): void {
  let byPrefix = remembered.get(owner);
  if (!byPrefix) {
    byPrefix = new Map();
    remembered.set(owner, byPrefix);
  }
  byPrefix.set(prefix, id);
}

export function rememberedSelection(owner: object, prefix: string): string | null {
  return remembered.get(owner)?.get(prefix) ?? null;
}

export type Selection = {
  selectedId: string | null;
  select(id: string | null): void;
  // Both return the ID they moved to, so a caller can act on it right away
  // (the detail follows the selection) without waiting for a render.
  next(): string | null;
  prev(): string | null;
};

type State = {
  selectedId: string | null;
  flat: Task[];
  // The URL task the selection last followed; a different one is followed
  // as soon as it is in the list, which may be a few renders later.
  followedUrlId: string | null;
};

function has(flat: Task[], id: string): boolean {
  return flat.some((task) => task.id === id);
}

// The task that took the place of one that left the list: the first one after
// it that is still listed, else the nearest one before it.
function successor(previous: Task[], flat: Task[], id: string): string | null {
  const index = previous.findIndex((task) => task.id === id);
  if (index === -1) return null;
  const after = previous.slice(index + 1).find((task) => has(flat, task.id));
  if (after) return after.id;
  const before = previous
    .slice(0, index)
    .reverse()
    .find((task) => has(flat, task.id));
  return before?.id ?? null;
}

// Selection follows the task ID, not the position, so it survives regrouping,
// filtering and refetches.
export function useSelection(flat: Task[], opts: { urlId?: string | null } = {}): Selection {
  const urlId = opts.urlId ?? null;
  const [state, setState] = useState<State>({
    selectedId: urlId !== null && has(flat, urlId) ? urlId : null,
    flat,
    followedUrlId: urlId !== null && has(flat, urlId) ? urlId : null,
  });

  // Adjusted during render (not in an effect) so that a list change never
  // paints a frame with a stale selection.
  let current = state;
  if (state.flat !== flat || urlId !== state.followedUrlId) {
    let { selectedId, followedUrlId } = state;
    if (urlId === null) {
      followedUrlId = null;
    } else if (urlId !== followedUrlId && has(flat, urlId)) {
      selectedId = urlId;
      followedUrlId = urlId;
    }
    if (selectedId !== null && !has(flat, selectedId)) {
      selectedId = successor(state.flat, flat, selectedId);
    }
    if (
      selectedId !== state.selectedId ||
      flat !== state.flat ||
      followedUrlId !== state.followedUrlId
    ) {
      current = { selectedId, flat, followedUrlId };
      setState(current);
    }
  }

  const { selectedId } = current;

  const select = useCallback((id: string | null) => {
    setState((prev) => ({ ...prev, selectedId: id }));
  }, []);

  const step = useCallback(
    (delta: 1 | -1): string | null => {
      if (flat.length === 0) return null;
      const index = flat.findIndex((task) => task.id === selectedId);
      let target: Task | undefined;
      if (index === -1) target = delta === 1 ? flat[0] : flat[flat.length - 1];
      else target = flat[Math.min(Math.max(index + delta, 0), flat.length - 1)];
      const id = target?.id ?? null;
      setState((prev) => ({ ...prev, selectedId: id }));
      return id;
    },
    [flat, selectedId],
  );

  const next = useCallback(() => step(1), [step]);
  const prev = useCallback(() => step(-1), [step]);

  return { selectedId, select, next, prev };
}
