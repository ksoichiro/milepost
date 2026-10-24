import { useEffect, useRef } from "react";
import type { Task } from "../../api/types";
import { GroupHeader } from "./GroupHeader";
import { flatten, type Group } from "./grouping";
import styles from "./TaskList.module.css";
import { TaskRow } from "./TaskRow";

type Props = {
  prefix: string;
  tasks: Task[];
  groups: Group[];
  selectedId: string | null;
  onSelect(id: string): void;
  onOpen(id: string): void;
};

export function TaskList({ prefix, tasks, groups, selectedId, onSelect, onOpen }: Props) {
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

  return (
    <div
      ref={listRef}
      role="listbox"
      aria-label="Tasks"
      className={styles.list}
      data-project={prefix}
    >
      {groups.map((group) => (
        <div key={group.key} role="group" aria-label={group.label} className={styles.group}>
          <GroupHeader group={group} />
          {group.tasks.map((task) => (
            <TaskRow
              key={task.id}
              task={task}
              selected={task.id === selectedId}
              focusable={task.id === focusId}
              onSelect={onSelect}
              onOpen={onOpen}
            />
          ))}
        </div>
      ))}
      {tasks.length === 0 && <p className={styles.empty}>No tasks match.</p>}
    </div>
  );
}
