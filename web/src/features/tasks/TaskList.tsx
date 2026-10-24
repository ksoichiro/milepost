import { useEffect, useLayoutEffect, useRef } from "react";
import type { Task } from "../../api/types";
import type { PopoverField, PopoverLookups } from "./FieldPopover";
import { GroupHeader } from "./GroupHeader";
import { flatten, type Group } from "./grouping";
import styles from "./TaskList.module.css";
import { NewTaskRow } from "./NewTaskRow";
import { TaskRow, type RowEdit } from "./TaskRow";

type Props = {
  prefix: string;
  tasks: Task[];
  groups: Group[];
  selectedId: string | null;
  editing: { id: string; field: RowEdit } | null;
  lookups: PopoverLookups;
  onSelect(id: string): void;
  onOpen(id: string): void;
  onEdit(id: string, edit: RowEdit | null): void;
  onPick(task: Task, field: PopoverField, value: string | null): void;
  onRename(task: Task, title: string): void;
  // The key of the group a new-task row is open in, if any.
  creatingIn: string | null;
  onAdd(group: Group): void;
  onCreate(group: Group, title: string): Promise<void>;
  onCancelCreate(): void;
};

export function TaskList({
  prefix,
  tasks,
  groups,
  selectedId,
  editing,
  lookups,
  onSelect,
  onOpen,
  onEdit,
  onPick,
  onRename,
  creatingIn,
  onAdd,
  onCreate,
  onCancelCreate,
}: Props) {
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

  return (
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
      className={styles.list}
      data-project={prefix}
    >
      {groups.map((group) => (
        <div key={group.key} role="group" aria-label={group.label} className={styles.group}>
          <GroupHeader group={group} onAdd={onAdd} />
          {creatingIn === group.key && (
            <NewTaskRow
              group={group}
              onSubmit={(title) => onCreate(group, title)}
              onCancel={onCancelCreate}
            />
          )}
          {group.tasks.map((task) => (
            <TaskRow
              key={task.id}
              task={task}
              selected={task.id === selectedId}
              focusable={task.id === focusId}
              editing={editing?.id === task.id ? editing.field : null}
              lookups={lookups}
              onSelect={onSelect}
              onOpen={onOpen}
              onEdit={onEdit}
              onPick={onPick}
              onRename={onRename}
            />
          ))}
        </div>
      ))}
      {tasks.length === 0 && creatingIn === null && <p className={styles.empty}>No tasks match.</p>}
    </div>
  );
}
