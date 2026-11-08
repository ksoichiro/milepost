import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { useCreateTask } from "../../api/mutations";
import { queryKeys } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import { NewTaskRow } from "../tasks/NewTaskRow";
import { StatusDot } from "../tasks/TaskRow";
import styles from "./Section.module.css";

const childGroup = { key: "children", label: "Children", field: {}, tasks: [] };

export function Children({ task }: { task: TaskDetail }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const createTask = useCreateTask(task.prefix);
  const [adding, setAdding] = useState(false);
  const children = task.children ?? [];

  function open(id: string) {
    void navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix: task.prefix, id },
      search: true,
    });
  }

  async function add(title: string) {
    try {
      const created = await createTask.mutateAsync({ title, parent: task.display_id });
      void qc.invalidateQueries({ queryKey: queryKeys.task(task.display_id) });
      setAdding(false);
      // null: queued while offline, so there is no task to open yet.
      if (created !== null) open(created.display_id);
    } catch {
      // Already reported; the row stays open so the title is kept.
    }
  }

  return (
    <section className={styles.section} aria-label="Children">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Children</h3>
        <button type="button" className={styles.link} onClick={() => setAdding(true)}>
          Add child
        </button>
      </div>
      {children.length > 0 && (
        <ul className={styles.list}>
          {children.map((child) => (
            <li key={child.id}>
              <button type="button" className={styles.item} onClick={() => open(child.display_id)}>
                <StatusDot name={child.status_name} category={child.status_category} />
                <span className={styles.id}>{child.display_id}</span>
                <span className={styles.title}>{child.title}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {adding && <NewTaskRow group={childGroup} onSubmit={add} onCancel={() => setAdding(false)} />}
    </section>
  );
}
