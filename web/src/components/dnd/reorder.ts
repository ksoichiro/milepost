import { PointerSensor, useDraggable, useDroppable, useSensor, useSensors } from "@dnd-kit/core";
import { createContext, useCallback, useContext } from "react";
import type { MoveInput } from "../../api/types";
import type { Side } from "./side";

export function planReorder(activeId: string, overId: string, side: Side): MoveInput | null {
  if (activeId === overId) return null;
  return side === "before" ? { before: overId } : { after: overId };
}

// A small distance keeps a plain click on a row from starting a drag.
export function useDragSensors() {
  return useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 6 } }));
}

export type Over = { overId: string; side: Side };
export type State = { activeId: string | null; over: Over | null };

// Null outside a ReorderList and for a coarse pointer, which makes
// useReorderRow inert.
export const ReorderContext = createContext<State | null>(null);

const noRef = () => {};

// The row takes rowRef (drop target) and the handle takes handleRef and
// handleProps (drag source). Hooks run unconditionally, so a row outside a
// ReorderList is inert through the context value, not through a branch.
export function useReorderRow(id: string) {
  const state = useContext(ReorderContext);
  const drag = useDraggable({ id, disabled: state === null });
  const drop = useDroppable({ id, disabled: state === null });
  const { setNodeRef: setDragRef } = drag;
  const { setNodeRef: setDropRef } = drop;
  // Stable, so that droppables are not unobserved and re-observed on every
  // re-render while dragging.
  const handleRef = useCallback((el: HTMLElement | null) => setDragRef(el), [setDragRef]);
  const rowRef = useCallback((el: HTMLElement | null) => setDropRef(el), [setDropRef]);

  if (state === null) {
    return {
      rowRef: noRef,
      handleRef: noRef,
      handleProps: {} as Record<string, unknown>,
      dragging: false,
      dropSide: null as Side | null,
    };
  }
  return {
    rowRef,
    handleRef,
    // dnd-kit's own attributes are left out: they describe a keyboard
    // sortable that does not exist here.
    handleProps: {
      ...drag.listeners,
      "aria-label": "Drag to reorder",
      role: "button",
      tabIndex: -1,
    } as Record<string, unknown>,
    dragging: state.activeId === id,
    dropSide: state.over?.overId === id && state.activeId !== id ? state.over.side : null,
  };
}
