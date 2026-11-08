import { createElement, Fragment, type ReactNode } from "react";
import { afterEach, vi } from "vitest";

type Rect = { top: number; height: number; left?: number; width?: number };
type Handler = (event: unknown) => void;

// Hoisted because vi.mock runs before the imports below it.
const state = vi.hoisted(() => ({
  handlers: {} as Record<string, Handler | undefined>,
  droppables: new Map<string, Record<string, unknown>>(),
}));

// The real DndContext needs pointer geometry jsdom does not have. This stand-in
// renders children and records the handlers so that a test can fire the drag
// events itself. The rest of the library (sensors, types) stays real.
vi.mock("@dnd-kit/core", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@dnd-kit/core")>();
  return {
    ...actual,
    DndContext: (props: {
      children?: ReactNode;
      onDragStart?: Handler;
      onDragEnd?: Handler;
      onDragCancel?: Handler;
      onDragOver?: Handler;
      onDragMove?: Handler;
    }) => {
      state.handlers.onDragStart = props.onDragStart;
      state.handlers.onDragEnd = props.onDragEnd;
      state.handlers.onDragCancel = props.onDragCancel;
      state.handlers.onDragOver = props.onDragOver;
      state.handlers.onDragMove = props.onDragMove;
      return createElement(Fragment, null, props.children);
    },
    DragOverlay: () => null,
    useDraggable: () => ({
      attributes: {},
      listeners: { "data-drag-listeners": "true" },
      setNodeRef: () => {},
      isDragging: false,
      transform: null,
    }),
    useDroppable: (options: { id: string | number }) => {
      state.droppables.set(String(options.id), options);
      return { setNodeRef: () => {}, isOver: false };
    },
  };
});

// A test that never calls mockDndKit() must not see rows registered by an
// earlier test in the same file.
afterEach(() => state.droppables.clear());

// Where the pointer is: it went down at clientY and has moved deltaY since,
// over a target with the rect `over`.
export type Pointer = { clientY: number; deltaY: number; over: Rect };

const still: Pointer = { clientY: 0, deltaY: 0, over: { top: 0, height: 0 } };

// The fields of a DragMoveEvent or DragEndEvent the components read.
function dragEvent(activeId: string, overId: string | null, pointer: Pointer) {
  return {
    active: { id: activeId },
    activatorEvent: { clientY: pointer.clientY },
    delta: { x: 0, y: pointer.deltaY },
    over: overId === null ? null : { id: overId, rect: pointer.over },
  };
}

// The side of a drop is read from the newest pointer position on the window,
// which a real drag reports through pointermove before dnd-kit's events.
function movePointer(pointer: Pointer): void {
  window.dispatchEvent(
    new MouseEvent("pointermove", { clientY: pointer.clientY + pointer.deltaY }),
  );
}

// The latest options a row passed to useDroppable, for asserting `disabled`.
export function droppableOptions(id: string): Record<string, unknown> | undefined {
  return state.droppables.get(id);
}

// Importing this file installs the mock. Call mockDndKit() in the test that
// renders a drag and drop list to reset the recorded handlers and get the
// controls that fire drag events.
export function mockDndKit() {
  state.handlers = {};
  state.droppables.clear();
  const fire = (name: string, event: unknown) => state.handlers[name]?.(event);
  return {
    start(activeId: string): void {
      fire("onDragStart", { active: { id: activeId } });
    },
    move(activeId: string, overId: string | null, pointer: Pointer = still): void {
      movePointer(pointer);
      fire("onDragMove", dragEvent(activeId, overId, pointer));
    },
    end(activeId: string, overId: string | null, pointer: Pointer = still): void {
      movePointer(pointer);
      fire("onDragEnd", dragEvent(activeId, overId, pointer));
    },
    cancel(): void {
      fire("onDragCancel", {});
    },
  };
}
