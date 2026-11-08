import {
  PointerSensor,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
  type DndContextProps,
  type DragEndEvent,
  type DragOverEvent,
} from "@dnd-kit/core";
import { createContext, useCallback, useContext, useEffect, useRef } from "react";
import type { MoveInput } from "../../api/types";
import { sideOfPointer, type Side } from "./side";

// ids is the list order. A drop next to the row's current neighbour on the
// side facing it leaves the order unchanged, so it sends no move.
export function planReorder(
  activeId: string,
  overId: string,
  side: Side,
  ids: readonly string[],
): MoveInput | null {
  if (activeId === overId) return null;
  const from = ids.indexOf(activeId);
  const to = ids.indexOf(overId);
  if (from !== -1 && to !== -1 && to - from === (side === "before" ? 1 : -1)) return null;
  return side === "before" ? { before: overId } : { after: overId };
}

// A small distance keeps a plain click on a row from starting a drag.
export function useDragSensors() {
  return useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 6 } }));
}

// While a drag is active no key reaches the app: dnd-kit cancels on Escape
// without preventDefault, so the window-level shortcuts would also close the
// detail pane, and other keys would act on a list that is mid-move. This runs
// in the capture phase on the window, before anything else, including the
// capture listener on the document that an open Radix popover or dialog may
// have added before the drag started. Escape keeps propagating because
// dnd-kit's cancel listener sits on the document in the bubble phase.
// preventDefault alone keeps it from the shortcuts, Radix layers and the
// Escape handlers of inputs, which all skip handled events.
export function blockKeysWhileDragging(event: KeyboardEvent): void {
  event.preventDefault();
  if (event.key !== "Escape") event.stopPropagation();
}

export function useKeyGuard(dragging: boolean): void {
  useEffect(() => {
    if (!dragging) return;
    window.addEventListener("keydown", blockKeysWhileDragging, true);
    return () => window.removeEventListener("keydown", blockKeysWhileDragging, true);
  }, [dragging]);
}

// The newest pointer clientY, read from the window so it does not depend on
// any element that a re-render may remove mid-drag. The capture phase keeps
// it ahead of dnd-kit's own listeners, so a drag end sees the position of the
// release. It only writes a ref, so listening outside a drag costs no render.
// The caller seeds the ref at drag start and clears it at the end.
export function useLatestPointerY() {
  const pointerY = useRef<number | null>(null);
  useEffect(() => {
    const track = (event: PointerEvent) => {
      pointerY.current = event.clientY;
    };
    window.addEventListener("pointermove", track, true);
    window.addEventListener("pointerup", track, true);
    return () => {
      window.removeEventListener("pointermove", track, true);
      window.removeEventListener("pointerup", track, true);
    };
  }, []);
  return pointerY;
}

// The clientY of the event that started a drag, or null when it has none.
export function startPointerY(event: { activatorEvent: Event | null }): number | null {
  const y = (event.activatorEvent as PointerEvent | null)?.clientY;
  return typeof y === "number" ? y : null;
}

export type Over = { overId: string; side: Side };
export type State = { activeId: string | null; over: Over | null };

// The target under the pointer after a dragover or dragmove. The side falls
// back from the pointer to the side tracked last, then to "after". Returns
// prev itself when nothing changed, so that setting it again re-renders nothing.
export function nextOver(
  prev: Over | null,
  event: DragOverEvent,
  pointerY: number | null,
): Over | null {
  const next: Over | null = event.over
    ? {
        overId: String(event.over.id),
        side: sideOfPointer(event, pointerY) ?? prev?.side ?? "after",
      }
    : null;
  return prev?.overId === next?.overId && prev?.side === next?.side ? prev : next;
}

// A position can be missing when the pointer left before the last measure;
// the side from the last dragover is the best remaining guess.
export function dropSide(event: DragEndEvent, last: Over | null, pointerY: number | null): Side {
  return sideOfPointer(event, pointerY) ?? last?.side ?? "after";
}

// Drag is pointer-only, so dnd-kit's keyboard instructions and live
// announcements would describe controls that do not exist.
export const silentAccessibility: DndContextProps["accessibility"] = {
  screenReaderInstructions: { draggable: "" },
  announcements: {
    onDragStart: () => undefined,
    onDragOver: () => undefined,
    onDragEnd: () => undefined,
    onDragCancel: () => undefined,
  },
};

// Null outside a ReorderList, which makes useReorderRow inert.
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
    // sortable that does not exist here. The handle only takes a pointer and
    // is hidden from assistive tech: Move up and Move down do the same job.
    handleProps: {
      ...drag.listeners,
      // A long press on a touch screen would open the browser's menu.
      onContextMenu: (event: Event) => event.preventDefault(),
      "data-drag-handle": "true",
    } as Record<string, unknown>,
    dragging: state.activeId === id,
    dropSide: state.over?.overId === id && state.activeId !== id ? state.over.side : null,
  };
}
