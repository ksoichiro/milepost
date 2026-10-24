import { Plus } from "lucide-react";
import type { Group } from "./grouping";
import styles from "./TaskList.module.css";

type Props = { group: Group; onAdd?: (group: Group) => void };

export function GroupHeader({ group, onAdd }: Props) {
  return (
    <div className={styles.header} data-group={group.key}>
      <span className={styles.label}>{group.label}</span>
      <span className={styles.count}>{group.tasks.length}</span>
      {onAdd && (
        <button
          type="button"
          className={styles.add}
          aria-label={`Add task to ${group.label}`}
          onClick={() => onAdd(group)}
        >
          <Plus size={14} aria-hidden />
        </button>
      )}
    </div>
  );
}
