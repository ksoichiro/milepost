import type { KeyboardEvent } from "react";
import type { StatusCategory, Task } from "../../api/types";
import { isFinished } from "./grouping";
import { bodyLength, richness } from "./richness";
import styles from "./TaskRow.module.css";

export function RichnessBar({ body }: { body: string | null | undefined }) {
  const level = richness(body);
  const length = bodyLength(body);
  return (
    <span
      className={styles.richness}
      data-level={level}
      title={`${length} characters`}
      aria-label={`Body ${length} characters`}
    >
      {[1, 2, 3].map((segment) => (
        <span key={segment} className={styles.segment} data-lit={segment <= level || undefined} />
      ))}
    </span>
  );
}

// The look follows the fixed category, never the status name, so renamed or
// added statuses keep their meaning.
export function StatusDot({ name, category }: { name: string; category: StatusCategory }) {
  return <span className={styles.dot} data-category={category} title={name} aria-label={name} />;
}

type Props = {
  task: Task;
  selected: boolean;
  focusable: boolean;
  onSelect(id: string): void;
  onOpen(id: string): void;
};

export function TaskRow({ task, selected, focusable, onSelect, onOpen }: Props) {
  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Enter") {
      event.preventDefault();
      onOpen(task.id);
    }
  }

  return (
    <div
      role="option"
      aria-selected={selected}
      tabIndex={focusable ? 0 : -1}
      className={styles.row}
      data-task-id={task.id}
      data-finished={isFinished(task) || undefined}
      onClick={() => onSelect(task.id)}
      onDoubleClick={() => onOpen(task.id)}
      onKeyDown={onKeyDown}
    >
      <span className={styles.id}>{task.display_id}</span>
      <RichnessBar body={task.body} />
      <StatusDot name={task.status_name} category={task.status_category} />
      <span className={styles.title}>{task.title}</span>
      {task.parent_display_id !== null && (
        <span className={styles.parent} title={`Parent ${task.parent_display_id}`}>
          {task.parent_display_id}
        </span>
      )}
      <span className={styles.chip}>{task.type_name}</span>
      {task.milestone_name !== null && (
        <span className={styles.chip} data-kind="milestone">
          {task.milestone_name}
        </span>
      )}
    </div>
  );
}
