import { useNavigate } from "@tanstack/react-router";
import { Unlink } from "lucide-react";
import { useState } from "react";
import { useLinkTasks, useUnlinkTasks } from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
import { TaskSearchPicker } from "./TaskSearchPicker";
import styles from "./Section.module.css";

export function Related({ task }: { task: TaskDetail }) {
  const navigate = useNavigate();
  const link = useLinkTasks();
  const unlink = useUnlinkTasks();
  const [adding, setAdding] = useState(false);
  const related = task.related ?? [];

  return (
    <section className={styles.section} aria-label="Related">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Related</h3>
        <button type="button" className={styles.link} onClick={() => setAdding(true)}>
          Add related
        </button>
      </div>
      {related.length > 0 && (
        <ul className={styles.list}>
          {related.map((other) => (
            <li key={other.display_id} className={styles.row}>
              <span className={styles.id}>{other.display_id}</span>
              <button
                type="button"
                className={styles.item}
                onClick={() =>
                  void navigate({
                    to: "/p/$prefix/tasks/$id",
                    params: { prefix: task.prefix, id: other.display_id },
                    search: true,
                  })
                }
              >
                <span className={styles.title}>{other.title}</span>
              </button>
              <button
                type="button"
                className={styles.icon}
                aria-label={`Unlink ${other.display_id}`}
                title={`Unlink ${other.display_id}`}
                onClick={() => unlink.mutate({ id: task.display_id, other: other.display_id })}
              >
                <Unlink size={14} aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      )}
      {adding && (
        <TaskSearchPicker
          exclude={task.display_id}
          onClose={() => setAdding(false)}
          onPick={(other) => {
            link.mutate({ id: task.display_id, other });
            setAdding(false);
          }}
        />
      )}
    </section>
  );
}
