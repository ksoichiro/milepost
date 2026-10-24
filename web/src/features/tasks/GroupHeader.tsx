import type { Group } from "./grouping";
import styles from "./TaskList.module.css";

export function GroupHeader({ group }: { group: Group }) {
  return (
    <div className={styles.header} data-group={group.key}>
      <span className={styles.label}>{group.label}</span>
      <span className={styles.count}>{group.tasks.length}</span>
    </div>
  );
}
