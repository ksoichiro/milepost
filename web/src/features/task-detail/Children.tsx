import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { useCreateTask } from "../../api/mutations";
import { queryKeys, useDescendants } from "../../api/queries";
import type { StatusCategory, Task, TaskDetail } from "../../api/types";
import { NewTaskRow } from "../tasks/NewTaskRow";
import { StatusDot } from "../tasks/TaskRow";
import mapStyles from "./Children.module.css";
import styles from "./Section.module.css";
import { TaskId } from "../../components/TaskId";

const childGroup = { key: "children", label: "Children", field: {}, tasks: [] };

// Open work first, so the counts read as "what is left" at a glance.
const categoryOrder: StatusCategory[] = [
  "in_progress",
  "waiting",
  "todo",
  "backlog",
  "done",
  "canceled",
];

type Row = { task: Task; depth: number };

// rows indents the depth-first list the server returns. A task whose parent
// is not in the list (the direct children while the map loads) sits at the top.
function rows(rootID: string, tasks: Task[]): Row[] {
  const depth = new Map<string, number>([[rootID, -1]]);
  return tasks.map((task) => {
    const d = (depth.get(task.parent_id ?? "") ?? -1) + 1;
    depth.set(task.id, d);
    return { task, depth: d };
  });
}

function counts(tasks: Task[]): string {
  const by = new Map<StatusCategory, number>();
  for (const task of tasks) by.set(task.status_category, (by.get(task.status_category) ?? 0) + 1);
  return categoryOrder
    .filter((category) => (by.get(category) ?? 0) > 0)
    .map((category) => `${by.get(category)} ${category.replace("_", " ")}`)
    .join(" · ");
}

// The children of a task and everything below them, in any project: the map
// of an undertaking (cross-project tree design 2.5).
export function Children({ task }: { task: TaskDetail }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const createTask = useCreateTask(task.prefix);
  // Without direct children there is nothing below, so no request, and a
  // cached map from before the last child left is not shown.
  const hasChildren = (task.children ?? []).length > 0;
  const descendants = useDescendants(task.display_id, hasChildren);
  const [adding, setAdding] = useState(false);
  const list = hasChildren ? (descendants.data ?? task.children ?? []) : [];
  const tree = rows(task.id, list);

  function open(prefix: string, id: string) {
    void navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix, id },
      search: true,
    });
  }

  async function add(title: string) {
    try {
      const created = await createTask.mutateAsync({ title, parent: task.display_id });
      void qc.invalidateQueries({ queryKey: queryKeys.task(task.display_id) });
      setAdding(false);
      // null: queued while offline, so there is no task to open yet.
      if (created !== null) open(task.prefix, created.display_id);
    } catch {
      // Already reported; the row stays open so the title is kept.
    }
  }

  return (
    <section className={styles.section} aria-label="Children">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Children</h3>
        {list.length > 0 && <span className={mapStyles.counts}>{counts(list)}</span>}
        <button type="button" className={styles.link} onClick={() => setAdding(true)}>
          Add child
        </button>
      </div>
      {tree.length > 0 && (
        <ul className={styles.list}>
          {tree.map(({ task: child, depth }) => (
            <li key={child.id} style={{ paddingLeft: `${depth * 16}px` }}>
              <button
                type="button"
                className={styles.item}
                onClick={() => open(child.prefix, child.display_id)}
              >
                <StatusDot name={child.status_name} category={child.status_category} />
                <TaskId id={child.display_id} />
                <span className={styles.title}>{child.title}</span>
                {child.summary !== "" && <span className={mapStyles.summary}>{child.summary}</span>}
                <span className={mapStyles.status}>{child.status_name}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {adding && <NewTaskRow group={childGroup} onSubmit={add} onCancel={() => setAdding(false)} />}
    </section>
  );
}
