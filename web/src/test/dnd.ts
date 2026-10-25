import { createElement, type ReactNode } from "react";
import { vi } from "vitest";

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
    }) => {
      state.handlers.onDragStart = props.onDragStart;
      state.handlers.onDragEnd = props.onDragEnd;
      state.handlers.onDragCancel = props.onDragCancel;
      state.handlers.onDragOver = props.onDragOver;
      return createElement("div", null, props.children);
    },
    DragOverlay: () => null,
    useDraggable: () => ({
      attributes: { "data-draggable": "true" },
      listeners: undefined,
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

const zero: Rect = { top: 0, height: 0 };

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
    end(
      activeId: string,
      overId: string | null,
      rects: { active: Rect; over: Rect } = { active: zero, over: zero },
    ): void {
      fire("onDragEnd", {
        active: { id: activeId, rect: { current: { translated: rects.active } } },
        over: overId === null ? null : { id: overId, rect: rects.over },
      });
    },
    cancel(): void {
      fire("onDragCancel", {});
    },
  };
}
