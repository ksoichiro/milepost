import {
  DndContext,
  DragOverlay,
  pointerWithin,
  type DragEndEvent,
  type DragOverEvent,
} from "@dnd-kit/core";
import { useRef, useState, type ReactNode } from "react";
import type { MoveInput } from "../../api/types";
import {
  dropSide,
  nextOver,
  planReorder,
  ReorderContext,
  silentAccessibility,
  useDragSensors,
  useKeyGuard,
  type Over,
  type State,
} from "./reorder";
import { scrollAboveActivator } from "./side";

// Rows of one kind that are moved by a handle. The rows call useReorderRow.
// The handle takes no scroll gesture, so a touch screen drags it too. ids is
// the rows' order, which tells a drop that would not move the row.
export function ReorderList({
  ids,
  onMove,
  children,
}: {
  ids: readonly string[];
  onMove(id: string, move: MoveInput): void;
  children: ReactNode;
}) {
  const sensors = useDragSensors();
  const [state, setState] = useState<State>({ activeId: null, over: null });
  useKeyGuard(state.activeId !== null);
  // The scroll above the handle when the drag started.
  const startScroll = useRef(0);
  const scrolled = (event: DragOverEvent | DragEndEvent) =>
    scrollAboveActivator(event) - startScroll.current;

  // The newest over, which a drag end reads: the render's state can be one
  // dragmove behind it.
  const latestOver = useRef<Over | null>(null);

  function trackOver(event: DragOverEvent) {
    const next = nextOver(latestOver.current, event, scrolled(event));
    latestOver.current = next;
    setState((prev) => (prev.over === next ? prev : { ...prev, over: next }));
  }

  function finish() {
    latestOver.current = null;
    setState({ activeId: null, over: null });
  }

  function handleDragEnd(event: DragEndEvent) {
    const last = latestOver.current;
    finish();
    if (!event.over) return;
    const move = planReorder(
      String(event.active.id),
      String(event.over.id),
      dropSide(event, last, scrolled(event)),
      ids,
    );
    if (move) onMove(String(event.active.id), move);
  }

  return (
    <ReorderContext.Provider value={state}>
      <DndContext
        sensors={sensors}
        collisionDetection={pointerWithin}
        onDragStart={(event) => {
          startScroll.current = scrollAboveActivator(event);
          latestOver.current = null;
          setState({ activeId: String(event.active.id), over: null });
        }}
        // dragover fires only when the target changes, so the side is tracked
        // on move too: the line must match where handleDragEnd will land.
        onDragOver={trackOver}
        onDragMove={trackOver}
        onDragEnd={handleDragEnd}
        onDragCancel={finish}
        accessibility={silentAccessibility}
      >
        {children}
        {/* The dimmed source row and the drop line show the drag; nothing
            needs to follow the pointer. */}
        <DragOverlay>{null}</DragOverlay>
      </DndContext>
    </ReorderContext.Provider>
  );
}
