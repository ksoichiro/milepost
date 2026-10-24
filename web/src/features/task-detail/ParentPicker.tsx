import { useState } from "react";
import type { TaskDetail, UpdateTaskInput } from "../../api/types";
import { TaskSearchPicker } from "./TaskSearchPicker";
import styles from "./TaskSelectors.module.css";

type Props = {
  task: TaskDetail;
  onPatch(patch: UpdateTaskInput): void;
};

export function ParentPicker({ task, onPatch }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <div className={styles.parent}>
      <button
        type="button"
        className={styles.chip}
        aria-label={`Parent: ${task.parent_display_id ?? "none"}`}
        aria-expanded={open}
        onClick={() => setOpen((on) => !on)}
      >
        {task.parent_display_id ?? "No parent"}
      </button>
      {open && (
        <TaskSearchPicker
          prefix={task.prefix}
          exclude={task.display_id}
          onClose={() => setOpen(false)}
          onPick={(parent) => {
            onPatch({ parent });
            setOpen(false);
          }}
          onClear={() => {
            onPatch({ clear_parent: true });
            setOpen(false);
          }}
        />
      )}
    </div>
  );
}
