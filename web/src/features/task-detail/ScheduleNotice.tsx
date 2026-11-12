import { Link } from "@tanstack/react-router";
import type { TaskDetail } from "../../api/types";
import styles from "./ScheduleNotice.module.css";

// Editing a template changes what the schedule creates next, which is easy to
// miss on a task that looks like any other.
export function ScheduleNotice({ task }: { task: TaskDetail }) {
  const run = task.schedule_run;
  return (
    <>
      {task.schedule_template && (
        <p className={styles.notice} role="note">
          This task is the template of a schedule. Edits apply to the tasks it creates next.{" "}
          <Link to="/p/$prefix/schedules" params={{ prefix: task.prefix }}>
            Schedules
          </Link>
        </p>
      )}
      {run && (
        <p className={styles.notice} role="note">
          Created by schedule{" "}
          <Link
            to="/p/$prefix/tasks/$id"
            params={{ prefix: task.prefix, id: run.template_display_id }}
          >
            {run.template_display_id} {run.template_title}
          </Link>
        </p>
      )}
    </>
  );
}
