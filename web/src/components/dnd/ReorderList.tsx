import { PointerSensor, useSensor, useSensors } from "@dnd-kit/core";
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
