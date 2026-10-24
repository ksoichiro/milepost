import { useNavigate } from "@tanstack/react-router";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import { queryTouchesFinished, useLookups, useTasks } from "../../api/queries";
import type { Task } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { rememberListState } from "../../lib/lastVisited";
import { groupTasks } from "./grouping";
import type { TaskListSearch } from "./search";
import { TaskList } from "./TaskList";
import styles from "./TaskListPage.module.css";
import { TaskListToolbar } from "./TaskListToolbar";

type Props = {
  prefix: string;
  search: TaskListSearch;
  // Each route owns its navigate (typed by its own path), so it applies the
  // patch; the page only says what changed.
  onSearchChange(patch: Partial<TaskListSearch>): void;
  // The display ID from the detail route, which selects that row.
  openId?: string;
  detail?: ReactNode;
};

export function TaskListPage({ prefix, search, onSearchChange, openId, detail }: Props) {
  const { group, q, done } = search;
  const navigate = useNavigate();
  const tasksQuery = useTasks(prefix, q, done);
  const lookups = useLookups(prefix);

  // A changed filter or toggle is a new query with nothing cached yet. The
  // last list of this project stays on screen meanwhile (and while a rejected
  // filter shows its error) instead of flashing back to the skeleton.
  const [shown, setShown] = useState<{ prefix: string; tasks: Task[] } | null>(null);
  if (tasksQuery.data !== undefined && shown?.tasks !== tasksQuery.data) {
    setShown({ prefix, tasks: tasksQuery.data });
  }
  const tasks = tasksQuery.data ?? (shown?.prefix === prefix ? shown.tasks : undefined);

  // Task 10 replaces this with useSelection; until then a click picks a row
  // and the detail route's ID picks one when nothing was clicked.
  const [picked, setPicked] = useState<{ prefix: string; id: string } | null>(null);
  const opened = openId?.toUpperCase();
  const openedTask = tasks?.find((task) => task.display_id.toUpperCase() === opened);
  const selectedId = picked?.prefix === prefix ? picked.id : (openedTask?.id ?? null);

  useEffect(() => {
    rememberListState(prefix, { group, done });
  }, [prefix, group, done]);

  // A filter that names categories already shows finished tasks, so their
  // groups and rows are shown as if the toggle were on.
  const showDone = done || queryTouchesFinished(q);
  const groups = useMemo(
    () =>
      tasks === undefined
        ? []
        : groupTasks(
            tasks,
            group,
            { statuses: lookups.statuses ?? [], milestones: lookups.milestones ?? [] },
            { showDone, selectedId },
          ),
    [tasks, group, lookups.statuses, lookups.milestones, showDone, selectedId],
  );

  function onSelect(id: string) {
    setPicked({ prefix, id });
  }

  function onOpen(id: string) {
    const task = tasks?.find((candidate) => candidate.id === id);
    if (!task) return;
    setPicked({ prefix, id });
    void navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix, id: task.display_id },
      search: true,
    });
  }

  const filterRejected =
    tasksQuery.error instanceof ApiError &&
    (tasksQuery.error.status === 400 || tasksQuery.error.status === 422);

  let body: ReactNode;
  if (tasks !== undefined && !lookups.isPending) {
    body = (
      <TaskList
        prefix={prefix}
        tasks={tasks}
        groups={groups}
        selectedId={selectedId}
        onSelect={onSelect}
        onOpen={onOpen}
      />
    );
  } else if (tasksQuery.isError) {
    // A rejected filter is explained next to the field; anything else here.
    body = filterRejected ? null : <p className={styles.message}>Could not load tasks.</p>;
  } else {
    body = <Skeleton />;
  }

  return (
    <div className={styles.page} data-detail={detail !== undefined || undefined}>
      <section className={styles.listPane} aria-label="Task list">
        <h1 className={styles.visuallyHidden}>Tasks</h1>
        <TaskListToolbar
          q={q}
          group={group}
          done={done}
          doneDisabled={queryTouchesFinished(q)}
          error={tasksQuery.error}
          onChange={onSearchChange}
        />
        {body}
      </section>
      {detail !== undefined && <div className={styles.detailPane}>{detail}</div>}
    </div>
  );
}
