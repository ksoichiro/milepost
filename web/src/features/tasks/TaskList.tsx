import {
  DndContext,
  DragOverlay,
  pointerWithin,
  useDraggable,
  useDroppable,
  type DragEndEvent,
  type DragOverEvent,
} from "@dnd-kit/core";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";
import type { Task } from "../../api/types";
import {
  dropSide,
  nextOver,
  startPointerY,
  silentAccessibility,
  useDragSensors,
  useKeyGuard,
  useLatestPointerY,
  type Over,
} from "../../components/dnd/reorder";
import { finePointer } from "../../lib/pointer";
import { planDrop, type DropRequest, type DropTarget } from "./dropPlan";
import type { PopoverField, PopoverLookups } from "./FieldPopover";
import { GroupHeader } from "./GroupHeader";
import { flatten, isFinished, type Group } from "./grouping";
import styles from "./TaskList.module.css";
import { NewTaskRow } from "./NewTaskRow";
import { TaskRow, type RowEdit } from "./TaskRow";

type Props = {
  prefix: string;
  tasks: Task[];
  // Shown instead of the default line when there is no row.
  empty?: ReactNode;
  groups: Group[];
  selectedId: string | null;
  // Runs in flight by upper-case display ID; the value tells whether the run
  // is still queued. Optional so that a list without refine status type-checks.
  refining?: ReadonlyMap<string, boolean>;
  // Controls added to each row, such as the inbox's sort state.
  rowExtra?: (task: Task) => ReactNode;
  editing: { id: string; field: RowEdit } | null;
  lookups: PopoverLookups;
  onSelect(id: string): void;
  onOpen(id: string): void;
  onEdit(id: string, edit: RowEdit | null): void;
  onPick(task: Task, field: PopoverField, value: string | null): void;
  onRename(task: Task, title: string): void;
  // The rows ticked for a bulk edit, and the click on a row's checkbox.
  checkedIds?: ReadonlySet<string>;
  onCheck?(id: string, range: boolean): void;
  // The key of the group a new-task row is open in, if any.
  creatingIn: string | null;
  onAdd(group: Group): void;
  onCreate(group: Group, title: string): Promise<void>;
  onCancelCreate(): void;
  onDragStart(id: string): void;
  onDrop(request: Exclude<DropRequest, null>): void;
};

// Droppable and draggable ids carry their kind so that a row and a header
// can never collide.
const ROW = "row:";
const GROUP = "group:";

// The Task.id inside a draggable's id, the one place that knows its form.
const taskIdOf = (id: string | number) => String(id).slice(ROW.length);

// A fine pointer drags the whole row. A coarse one scrolls with that gesture,
// so the row stays the drop target and a grip becomes the drag source.
function DraggableTaskRow({
  droppable,
  fine,
  ...rest
}: Omit<ComponentProps<typeof TaskRow>, "dragHandle" | "dragging"> & {
  droppable: boolean;
  fine: boolean;
}) {
  const id = ROW + rest.task.id;
  const drag = useDraggable({ id });
  const drop = useDroppable({ id, disabled: !droppable });
  const { setNodeRef: setDragRef } = drag;
  const { setNodeRef: setDropRef } = drop;
  // Stable, so that droppables are not unobserved and re-observed on every
  // re-render while dragging.
  const ref = useCallback(
    (el: HTMLElement | null) => {
      setDragRef(el);
      setDropRef(el);
    },
    [setDragRef, setDropRef],
  );
  return (
    <TaskRow
      {...rest}
      dragHandle={
        fine
          ? { ref, listeners: drag.listeners }
          : { ref: setDropRef, listeners: drag.listeners, gripRef: setDragRef }
      }
      dragging={drag.isDragging}
    />
  );
}

function DroppableGroupHeader({
  group,
  onAdd,
  over,
}: {
  group: Group;
  onAdd(group: Group): void;
  over: boolean;
}) {
  const drop = useDroppable({ id: GROUP + group.key });
  return <GroupHeader group={group} onAdd={onAdd} over={over} dropRef={drop.setNodeRef} />;
}

function Overlay({ task }: { task: Task }) {
  return (
    <div className={styles.overlay}>
      <span>{task.display_id}</span>
      <span>{task.title}</span>
    </div>
  );
}

const noneChecked: ReadonlySet<string> = new Set();

export function TaskList({
  prefix,
  tasks,
  empty,
  groups,
  selectedId,
  refining,
  rowExtra,
  editing,
  lookups,
  onSelect,
  onOpen,
  onEdit,
  onPick,
  onRename,
  checkedIds = noneChecked,
  onCheck,
  creatingIn,
  onAdd,
  onCreate,
  onCancelCreate,
  onDragStart,
  onDrop,
}: Props) {
  const fine = finePointer();
  const sensors = useDragSensors();
  // Task.id of the dragged row, and the row or header under the pointer.
  const [activeId, setActiveId] = useState<string | null>(null);
  const [over, setOver] = useState<Over | null>(null);
  // The newest over, which a drag end reads: the render's `over` can be one
  // dragmove behind it.
  const latestOver = useRef<Over | null>(null);
  const pointerYRef = useLatestPointerY();
  const activeTask = tasks.find((task) => task.id === activeId);
  // A drop on the dragged row or on its own group header changes nothing, so
  // neither shows drop feedback.
  const activeGroup = groups.find((group) => group.tasks.some((task) => task.id === activeId));
  useKeyGuard(activeId !== null);

  // One row is reachable with Tab (roving focus): the selected one, or the
  // first when nothing is selected yet.
  const visible = flatten(groups);
  const focusId = visible.some((task) => task.id === selectedId) ? selectedId : visible[0]?.id;
  const listRef = useRef<HTMLDivElement>(null);

  // A selection moved by the keyboard brings its row into view. Focus moves
  // with it when it was on a row already: otherwise Enter would reach the row
  // that was focused before, not the selected one.
  useEffect(() => {
    const list = listRef.current;
    if (list === null || selectedId === null) return;
    const row = [...list.querySelectorAll<HTMLElement>("[data-task-id]")].find(
      (candidate) => candidate.dataset.taskId === selectedId,
    );
    if (!row) return;
    if (list.contains(document.activeElement) && document.activeElement !== row) {
      row.focus({ preventScroll: true });
    }
    // jsdom has no layout and leaves scrollIntoView out.
    if (typeof row.scrollIntoView === "function") row.scrollIntoView({ block: "nearest" });
  }, [selectedId]);

  // Moving a row down re-inserts its element, which drops focus to the body.
  // The row that had focus gets it back so the keyboard keeps working.
  const focusedRow = useRef<string | null>(null);
  const order = visible.map((task) => task.id).join(",");
  useLayoutEffect(() => {
    const id = focusedRow.current;
    const list = listRef.current;
    if (id === null || list === null || document.activeElement !== document.body) return;
    list.querySelector<HTMLElement>(`[data-task-id="${id}"]`)?.focus({ preventScroll: true });
  }, [order]);

  const list = (
    <div
      ref={listRef}
      onFocus={(event) => {
        focusedRow.current =
          (event.target as HTMLElement).closest<HTMLElement>("[data-task-id]")?.dataset.taskId ??
          null;
      }}
      onBlur={(event) => {
        // Focus that went to another control leaves the list for good.
        if (
          event.relatedTarget !== null &&
          !listRef.current?.contains(event.relatedTarget as Node)
        ) {
          focusedRow.current = null;
        }
      }}
      role="listbox"
      aria-label="Tasks"
      aria-multiselectable="true"
      className={styles.list}
      data-project={prefix}
    >
      {groups.map((group) => (
        <div key={group.key} role="group" aria-label={group.label} className={styles.group}>
          <DroppableGroupHeader
            group={group}
            onAdd={onAdd}
            over={over?.overId === GROUP + group.key && group !== activeGroup}
          />
          {creatingIn === group.key && (
            <NewTaskRow
              group={group}
              onSubmit={(title) => onCreate(group, title)}
              onCancel={onCancelCreate}
            />
          )}
          {group.tasks.map((task) => {
            const queued = refining?.get(task.display_id.toUpperCase());
            const rowProps = {
              task,
              refine:
                queued === undefined
                  ? undefined
                  : queued
                    ? ("waiting" as const)
                    : ("running" as const),
              selected: task.id === selectedId,
              focusable: task.id === focusId,
              editing: editing?.id === task.id ? editing.field : null,
              lookups,
              onSelect,
              onOpen,
              onEdit,
              onPick,
              onRename,
              checked: checkedIds.has(task.id),
              checkVisible: checkedIds.size > 0,
              onCheck,
              extra: rowExtra?.(task),
            };
            return (
              <DraggableTaskRow
                key={task.id}
                {...rowProps}
                fine={fine}
                // Finished tasks sort below open ones, so a drop across that
                // boundary has no position and is refused up front.
                droppable={activeTask === undefined || isFinished(activeTask) === isFinished(task)}
                dropSide={over?.overId === ROW + task.id && task.id !== activeId ? over.side : null}
              />
            );
          })}
        </div>
      ))}
      {tasks.length === 0 &&
        creatingIn === null &&
        (empty ?? <p className={styles.empty}>No tasks match.</p>)}
    </div>
  );

  function trackOver(event: DragOverEvent) {
    const next = nextOver(latestOver.current, event, pointerYRef.current);
    latestOver.current = next;
    setOver(next);
  }

  function finish() {
    latestOver.current = null;
    pointerYRef.current = null;
    setActiveId(null);
    setOver(null);
  }

  function handleDragEnd(event: DragEndEvent) {
    const last = latestOver.current;
    const pointerY = pointerYRef.current;
    finish();
    if (!event.over) return;
    const overId = String(event.over.id);
    const target: DropTarget = overId.startsWith(GROUP)
      ? { kind: "group", groupKey: overId.slice(GROUP.length) }
      : {
          kind: "row",
          taskId: taskIdOf(overId),
          side: dropSide(event, last, pointerY),
        };
    const request = planDrop(groups, taskIdOf(event.active.id), target);
    if (request) onDrop(request);
  }

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={pointerWithin}
      onDragStart={(event) => {
        const id = taskIdOf(event.active.id);
        pointerYRef.current = startPointerY(event);
        latestOver.current = null;
        setActiveId(id);
        onDragStart(id);
      }}
      // dragover fires only when the target changes, so the side is tracked
      // on move too: the line must match where handleDragEnd will land.
      onDragOver={trackOver}
      onDragMove={trackOver}
      onDragEnd={handleDragEnd}
      onDragCancel={finish}
      accessibility={silentAccessibility}
    >
      {list}
      <DragOverlay
        // dnd-kit sizes the overlay to the drag source, which on a touch
        // screen is the grip; the overlay shows the task, so it sizes to that.
        style={fine ? undefined : { width: "auto", height: "auto" }}
        // The drop animation first scrolls the drag source into view, and the
        // source still sits where the drag started until the move re-renders,
        // so a drag that auto-scrolled would jump the page back on drop.
        dropAnimation={null}
      >
        {activeTask ? <Overlay task={activeTask} /> : null}
      </DragOverlay>
    </DndContext>
  );
}
