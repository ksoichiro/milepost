import { useNavigate } from "@tanstack/react-router";
import { useUpdateTask } from "../../api/mutations";
import { useLookups, useTask } from "../../api/queries";
import type { UpdateTaskInput } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { copyLaunchText, copyTaskId } from "../../lib/launchText";
import { usePaseoStart } from "../paseo/usePaseoStart";
import { useShortcuts } from "../../lib/useShortcuts";
import { Activity } from "./Activity";
import { Children } from "./Children";
import { CommentBox } from "./CommentBox";
import { PullRequests } from "./PullRequests";
import { Related } from "./Related";
import { TaskBody } from "./TaskBody";
import { TaskHeader } from "./TaskHeader";
import { TaskSelectors } from "./TaskSelectors";
import styles from "./TaskDetail.module.css";

export function TaskDetail({ id, prefix }: { id: string; prefix: string }) {
  const navigate = useNavigate();
  const taskQuery = useTask(id);
  const lookups = useLookups(prefix);
  const updateTask = useUpdateTask(prefix);
  // Autosave reports its own failures (see useAutosave).
  const autosaveTask = useUpdateTask(prefix, { quiet: true });
  const task = taskQuery.data;
  const paseo = usePaseoStart(prefix, task);

  // j/k and Escape come from the list scope, which lets its keys through (see
  // TaskListPage); only the detail's own keys live here. "global" because
  // opening the detail by URL mounts it before the list pushes its scope, so
  // it can sit below the list's and would otherwise never fire.
  useShortcuts([
    { keys: "y", when: "global", handler: () => task && copyTaskId(task) },
    { keys: "shift+y", when: "global", handler: () => task && copyLaunchText(task) },
    { keys: "shift+s", when: "global", handler: paseo.request },
  ]);

  if (task === undefined) {
    return (
      <section className={styles.detail} aria-label={`Task ${id}`}>
        {taskQuery.isError ? (
          <p className={styles.message}>Could not load {id}.</p>
        ) : (
          <Skeleton rows={4} />
        )}
      </section>
    );
  }

  const save = (patch: UpdateTaskInput) =>
    autosaveTask.mutateAsync({ id: task.display_id, patch }).then(() => undefined);

  return (
    <section className={styles.detail} aria-label={`Task ${id}`}>
      <TaskHeader
        task={task}
        startReason={paseo.reason}
        onStart={paseo.request}
        onSaveTitle={(title) => save({ title })}
        onClose={() =>
          // The list puts its own scroll back (see TaskListPage).
          void navigate({ to: "/p/$prefix", params: { prefix }, search: true, resetScroll: false })
        }
      />
      {!lookups.isPending && (
        <TaskSelectors
          task={task}
          lookups={{
            statuses: lookups.statuses ?? [],
            types: lookups.types ?? [],
            milestones: lookups.milestones ?? [],
          }}
          onPatch={(patch) => updateTask.mutate({ id: task.display_id, patch })}
        />
      )}
      <TaskBody
        task={task}
        onSave={(body) => save(body === "" ? { clear_body: true } : { body })}
      />
      <Children task={task} />
      <Related task={task} />
      <PullRequests task={task} />
      <section className={styles.activity} aria-label="Activity">
        <h3 className={styles.heading}>Activity</h3>
        <Activity
          comments={task.comments ?? []}
          activity={task.activity ?? []}
          refinements={task.refinements ?? []}
          task={task}
        />
        <CommentBox id={task.display_id} />
      </section>
      {paseo.dialog}
    </section>
  );
}
