import {
  DndContext,
  DragOverlay,
  pointerWithin,
  type DragEndEvent,
  type DragOverEvent,
} from "@dnd-kit/core";
import { useState, type ReactNode } from "react";
import type { MoveInput } from "../../api/types";
import { finePointer } from "../../lib/pointer";
import {
  planReorder,
  ReorderContext,
  useDragSensors,
  useKeyGuard,
  type Over,
  type State,
} from "./reorder";
import { sideOfPointer } from "./side";

// Rows of one kind that are moved by a handle. The rows call useReorderRow;
// a pointer that scrolls with the same gesture keeps the buttons only. ids
// is the rows' order, which tells a drop that would not move the row.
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

  if (!finePointer()) return <>{children}</>;

  function trackOver(event: DragOverEvent) {
    const overId = event.over ? String(event.over.id) : null;
    setState((prev) => {
      const side = sideOfPointer(event) ?? prev.over?.side ?? "after";
      const next: Over | null = overId === null ? null : { overId, side };
      if (prev.over?.overId === next?.overId && prev.over?.side === next?.side) return prev;
      return { ...prev, over: next };
    });
  }

  function finish() {
    setState({ activeId: null, over: null });
  }

  function handleDragEnd(event: DragEndEvent) {
    // A position can be missing when the pointer left before the last
    // measure; the side from the last dragover is the best remaining guess.
    const fallback = state.over?.side ?? "after";
    finish();
    if (!event.over) return;
    const move = planReorder(
      String(event.active.id),
      String(event.over.id),
      sideOfPointer(event) ?? fallback,
      ids,
    );
    if (move) onMove(String(event.active.id), move);
  }

  return (
    <ReorderContext.Provider value={state}>
      <DndContext
        sensors={sensors}
        collisionDetection={pointerWithin}
        onDragStart={(event) => setState({ activeId: String(event.active.id), over: null })}
        // dragover fires only when the target changes, so the side is tracked
        // on move too: the line must match where handleDragEnd will land.
        onDragOver={trackOver}
        onDragMove={trackOver}
        onDragEnd={handleDragEnd}
        onDragCancel={finish}
        // Drag is pointer-only, so dnd-kit's keyboard instructions and live
        // announcements would describe controls that do not exist.
        accessibility={{
          screenReaderInstructions: { draggable: "" },
          announcements: {
            onDragStart: () => undefined,
            onDragOver: () => undefined,
            onDragEnd: () => undefined,
            onDragCancel: () => undefined,
          },
        }}
      >
        {children}
        {/* The dimmed source row and the drop line show the drag; nothing
            needs to follow the pointer. */}
        <DragOverlay>{null}</DragOverlay>
      </DndContext>
    </ReorderContext.Provider>
  );
}
