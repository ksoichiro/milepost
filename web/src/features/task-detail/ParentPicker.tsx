import { useState } from "react";
import { useOnline } from "../../lib/online";
import type { TaskDetail, UpdateTaskInput } from "../../api/types";
import { TaskSearchPicker } from "./TaskSearchPicker";
import styles from "./TaskSelectors.module.css";

type Props = {
  task: TaskDetail;
  onPatch(patch: UpdateTaskInput): void;
};

// The picker searches every project: an undertaking groups tasks of several
// repositories under one parent.
export function ParentPicker({ task, onPatch }: Props) {
  const [open, setOpen] = useState(false);
  const online = useOnline();
  return (
    <div className={styles.parent}>
      <button
        type="button"
        className={styles.chip}
        aria-label={`Parent: ${task.parent_display_id ?? "none"}`}
        aria-expanded={open}
        disabled={!online}
        title={online ? undefined : "offline"}
        onClick={() => setOpen((on) => !on)}
      >
        {task.parent_display_id ?? "No parent"}
      </button>
      {open && online && (
        <TaskSearchPicker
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
