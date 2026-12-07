import { useCallback, useMemo, useState } from "react";
import type { Task } from "../../api/types";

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

export type Checked = {
  // The checked tasks that are listed now, in list order.
  tasks: Task[];
  has(id: string): boolean;
  toggle(id: string): void;
  // Checks every row between the last toggled one (else `cursorId`, the row the
  // keyboard is on) and `id`.
  range(id: string, cursorId: string | null): void;
  clear(): void;
  // Unticks these rows only.
  remove(ids: string[]): void;
};

type CheckedState = { ids: ReadonlySet<string>; anchor: string | null };

// The rows ticked for a bulk edit. Kept by task ID like the selection, so it
// survives regrouping and refetches. A task that leaves the list (a filter, a
// finished status) is not reported but stays in the set, so it is checked
// again if it comes back.
export function useChecked(flat: Task[]): Checked {
  const [state, setState] = useState<CheckedState>({ ids: new Set(), anchor: null });

  const toggle = useCallback((id: string) => {
    setState(({ ids }) => {
      const next = new Set(ids);
      if (!next.delete(id)) next.add(id);
      return { ids: next, anchor: id };
    });
  }, []);

  const range = useCallback(
    (id: string, cursorId: string | null) => {
      setState(({ ids, anchor }) => {
        const to = flat.findIndex((task) => task.id === id);
        const from = flat.findIndex((task) => task.id === (anchor ?? cursorId ?? id));
        if (to === -1) return { ids, anchor };
        const [first, last] = from === -1 ? [to, to] : [Math.min(from, to), Math.max(from, to)];
        const next = new Set(ids);
        for (const task of flat.slice(first, last + 1)) next.add(task.id);
        return { ids: next, anchor: id };
      });
    },
    [flat],
  );

  const clear = useCallback(() => setState({ ids: new Set(), anchor: null }), []);
  // Unticks some rows and keeps the rest, for a bulk action that only took part
  // of the set.
  const remove = useCallback((ids: string[]) => {
    setState((current) => {
      const next = new Set(current.ids);
      for (const id of ids) next.delete(id);
      return { ids: next, anchor: current.anchor };
    });
  }, []);
  const has = useCallback((id: string) => state.ids.has(id), [state.ids]);
  const tasks = useMemo(() => flat.filter((task) => state.ids.has(task.id)), [flat, state.ids]);

  return { tasks, has, toggle, range, clear, remove };
}
