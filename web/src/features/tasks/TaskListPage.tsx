import { useNavigate, useRouter } from "@tanstack/react-router";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import { queryTouchesFinished, useLookups, useTasks } from "../../api/queries";
import type { Task } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { copyText } from "../../lib/clipboard";
import { rememberListState } from "../../lib/lastVisited";
import { useShortcuts } from "../../lib/useShortcuts";
import { flatten, groupTasks } from "./grouping";
import type { TaskListSearch } from "./search";
import { rememberedSelection, rememberSelection, useSelection } from "./selection";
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

  const opened = openId?.toUpperCase();
  const openedTask = tasks?.find((task) => task.display_id.toUpperCase() === opened);

  useEffect(() => {
    rememberListState(prefix, { group, done });
  }, [prefix, group, done]);

  // A filter that names categories already shows finished tasks, so their
  // groups and rows are shown as if the toggle were on.
  const doneDisabled = queryTouchesFinished(q);
  const showDone = done || doneDisabled;
  const groupLookups = useMemo(
    () => ({ statuses: lookups.statuses ?? [], milestones: lookups.milestones ?? [] }),
    [lookups.statuses, lookups.milestones],
  );
  // The selected ID only keeps an empty group's header on screen, which adds
  // no rows, so the row order the selection moves through is computed without
  // it; that breaks the cycle between the selection and the groups.
  const flat = useMemo(
    () =>
      tasks === undefined
        ? []
        : flatten(groupTasks(tasks, group, groupLookups, { showDone, selectedId: null })),
    [tasks, group, groupLookups, showDone],
  );
  const router = useRouter();
  // Read once: it only restores the row that was selected before a remount.
  const [restoredId] = useState(() => rememberedSelection(router, prefix));
  const selection = useSelection(flat, {
    urlId: openId !== undefined ? (openedTask?.id ?? null) : restoredId,
  });
  const { selectedId } = selection;
  useEffect(() => {
    // A fresh mount has no selection until its data arrives; that must not
    // erase the row it is about to restore.
    if (selectedId !== null) rememberSelection(router, prefix, selectedId);
  }, [router, prefix, selectedId]);
  const groups = useMemo(
    () =>
      tasks === undefined ? [] : groupTasks(tasks, group, groupLookups, { showDone, selectedId }),
    [tasks, group, groupLookups, showDone, selectedId],
  );

  const detailOpen = openId !== undefined;

  function open(id: string | null) {
    const task = tasks?.find((candidate) => candidate.id === id);
    if (!task) return;
    selection.select(task.id);
    void navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix, id: task.display_id },
      search: true,
    });
  }

  // With the detail open, the detail follows the selection.
  function moveTo(id: string | null) {
    if (detailOpen && id !== null && id !== openedTask?.id) open(id);
  }

  function onSelect(id: string) {
    selection.select(id);
    moveTo(id);
  }

  const selectedTask = flat.find((task) => task.id === selectedId);

  useShortcuts([
    { keys: "j", when: "list", handler: () => moveTo(selection.next()) },
    { keys: "arrowdown", when: "list", handler: () => moveTo(selection.next()) },
    { keys: "k", when: "list", handler: () => moveTo(selection.prev()) },
    { keys: "arrowup", when: "list", handler: () => moveTo(selection.prev()) },
    { keys: "enter", when: "list", handler: () => open(selectedId) },
    {
      keys: "escape",
      when: "list",
      handler: () => {
        if (detailOpen) {
          void navigate({ to: "/p/$prefix", params: { prefix }, search: true });
          return;
        }
        const active = document.activeElement;
        if (active instanceof HTMLElement && active.matches('[data-shortcut="filter"]')) {
          active.blur();
        }
      },
    },
    {
      keys: "/",
      when: "list",
      handler: () => {
        document.querySelector<HTMLElement>('[data-shortcut="filter"]')?.focus();
      },
    },
    {
      keys: "h",
      when: "list",
      handler: () => {
        if (!doneDisabled) onSearchChange({ done: !done });
      },
    },
    { keys: "g p", when: "list", handler: () => onSearchChange({ group: "priority" }) },
    { keys: "g s", when: "list", handler: () => onSearchChange({ group: "status" }) },
    { keys: "g m", when: "list", handler: () => onSearchChange({ group: "milestone" }) },
    {
      keys: "y",
      when: "list",
      handler: () => {
        if (selectedTask) void copyText(selectedTask.display_id);
      },
    },
  ]);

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
        onOpen={open}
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
          doneDisabled={doneDisabled}
          error={tasksQuery.error}
          onChange={onSearchChange}
        />
        {body}
      </section>
      {detail !== undefined && <div className={styles.detailPane}>{detail}</div>}
    </div>
  );
}
