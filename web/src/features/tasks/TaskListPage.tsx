import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent,
  type ReactNode,
} from "react";
import { ApiError } from "../../api/client";
import { useCreateTask, useMoveTask, useStartAISearch, useUpdateTask } from "../../api/mutations";
import { errorMessage, queuedMessage } from "../../api/mutations.tasks";
import {
  queryTouchesFinished,
  useInbox,
  useInboxSorts,
  useLookups,
  useAISearch,
  useRefineStatus,
  useTasks,
} from "../../api/queries";
import type { CreateTaskInput, SavedFilter, Task, UpdateTaskInput } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { toast } from "../../components/Toast";
import { copyText } from "../../lib/clipboard";
import { rememberListState } from "../../lib/lastVisited";
import { useAgentStart } from "../agent/useAgentStart";
import { useBulkAgentStart } from "../agent/useBulkAgentStart";
import { AskFab } from "../chat/AskFab";
import { SortedRecently } from "../inbox/SortedRecently";
import { SortRowControls } from "../inbox/SortRowControls";
import { useSettleFinishedSorts } from "../inbox/sorting";
import { useViewport } from "../../lib/useViewport";
import { usePreferences } from "../../lib/preferences";
import { useShortcuts } from "../../lib/useShortcuts";
import type { PopoverField } from "./FieldPopover";
import { flatten, groupTasks, type Group } from "./grouping";
import type { TaskListSearch } from "./search";
import type { DropRequest } from "./dropPlan";
import { useChecked, useSelection } from "./selection";
import { showUndoToast, useUndoableUpdate } from "./useUndoableUpdate";
import { planUndo } from "./undoPatch";
import { BulkBar, type BulkField, type LabelMode } from "./BulkBar";
import { takeCreateRequest, useCreateRequested } from "./createRequest";
import {
  clampDetailWidth,
  detailKeyStep,
  detailMaxWidth,
  detailMinWidth,
  rememberDetailWidth,
  storedDetailWidth,
} from "./detailWidth";
import { NewTaskSheet } from "./NewTaskSheet";
import { EmptyTasks } from "./EmptyTasks";
import { TaskList } from "./TaskList";
import type { RowEdit } from "./TaskRow";
import styles from "./TaskListPage.module.css";
import { AISearchRow } from "./AISearchRow";
import { SavedFilters } from "./SavedFilters";
import { TaskListToolbar } from "./TaskListToolbar";
import { UnsentTasks } from "./UnsentTasks";
import { useUnsentTasks } from "./unsent";
import { focusEndEvent } from "../markdown-editor/focusEnd";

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

// The detail's fields are found by their data-shortcut name, as the filter
// is, so the list does not reach into the detail's components.
function focusDetailField(name: "body" | "detail-title" | "comment") {
  const field = document.querySelector<HTMLElement>(`[data-shortcut="${name}"]`);
  if (!field) return;
  if (!(field instanceof HTMLInputElement || field instanceof HTMLTextAreaElement)) {
    // A Markdown editor places its own cursor at the end.
    field.dispatchEvent(new CustomEvent(focusEndEvent));
    return;
  }
  field.focus();
  // The caret goes after the text, where an addition is typed.
  field.setSelectionRange(field.value.length, field.value.length);
}

const noPriorityGroup: Group = {
  key: "none",
  label: "No priority",
  field: { priority: null },
  tasks: [],
};

export function TaskListPage({ prefix, search, onSearchChange, openId, detail }: Props) {
  const { group, q, done, ai } = search;
  const navigate = useNavigate();
  const viewport = useViewport();
  // Below 1024px the page scrolls and the list is unmounted under the detail,
  // so its scroll is kept here and put back once the list is rendered again
  // (closing navigates without the router's reset to the top). Wider screens
  // scroll the list and the detail pane on their own and never move the page.
  const listScroll = useRef<number | null>(null);
  const tasksQuery = useTasks(prefix, q, done);
  const isInbox = useInbox()?.prefix === prefix;
  const inboxSorts = useInboxSorts(prefix, isInbox).data;
  useSettleFinishedSorts(prefix, inboxSorts);
  // The AI search row is open while a condition is typed (aiOpen) or while a
  // search is on screen (ai in the URL). The page stays mounted when the
  // project changes, so moving to another project closes an open row.
  const [aiOpenIn, setAiOpenIn] = useState<string | null>(null);
  if (aiOpenIn !== null && aiOpenIn !== prefix) setAiOpenIn(null);
  const aiOpen = aiOpenIn === prefix;
  const aiShown = aiOpen || ai !== undefined;
  const aiSearch = useAISearch(ai).data;
  const startAISearch = useStartAISearch(prefix);
  // A search that read the tasks limits the list to its picks, each with the
  // AI's reason.
  const picks = useMemo(
    () =>
      aiSearch !== undefined && aiSearch.state === "succeeded" && aiSearch.judged
        ? new Map((aiSearch.matches ?? []).map((match) => [match.task_id, match.reason]))
        : undefined,
    [aiSearch],
  );
  const rowExtra = useMemo(() => {
    if (!isInbox && picks === undefined) return undefined;
    const byTask = new Map((inboxSorts ?? []).map((sort) => [sort.task_id, sort]));
    return (task: Task) => (
      <>
        {isInbox && <SortRowControls inbox={prefix} task={task} sort={byTask.get(task.id)} />}
        {picks?.has(task.id) && (
          <span data-row-note="" className={styles.reason}>
            {picks.get(task.id)}
          </span>
        )}
      </>
    );
  }, [isInbox, inboxSorts, prefix, picks]);
  const lookups = useLookups(prefix);
  // The status query already polls while a run is in flight, so rows follow a
  // run without the task list itself being refetched.
  const running = useRefineStatus().data?.running;
  const refining = useMemo(
    () => new Map((running ?? []).map((run) => [run.display_id.toUpperCase(), run.queued])),
    [running],
  );

  // A changed filter or toggle is a new query with nothing cached yet. The
  // last list of this project stays on screen meanwhile (and while a rejected
  // filter shows its error) instead of flashing back to the skeleton.
  const [shown, setShown] = useState<{ prefix: string; tasks: Task[] } | null>(null);
  if (tasksQuery.data !== undefined && shown?.tasks !== tasksQuery.data) {
    setShown({ prefix, tasks: tasksQuery.data });
  }
  const listed = tasksQuery.data ?? (shown?.prefix === prefix ? shown.tasks : undefined);
  const tasks = useMemo(
    () => (picks === undefined ? listed : listed?.filter((task) => picks.has(task.id))),
    [listed, picks],
  );

  function closeAISearch() {
    setAiOpenIn(null);
    onSearchChange({ ai: undefined });
  }

  function runSavedAISearch(filter: SavedFilter) {
    startAISearch.mutate(
      { text: filter.text, saved_filter_id: filter.id },
      { onSuccess: (started) => onSearchChange({ ai: started.id }) },
    );
  }

  // Finished tasks the list leaves out are counted by the same filter with the
  // toggle on. The empty-list message and the toolbar count both use it.
  const doneDisabled = queryTouchesFinished(q);
  const showDone = done || doneDisabled;
  const hiddenQuery = useTasks(prefix, q, true, !showDone && picks === undefined);
  const hiddenFinished =
    tasks !== undefined && !showDone && picks === undefined && hiddenQuery.data !== undefined
      ? Math.max(0, hiddenQuery.data.length - tasks.length)
      : 0;

  const opened = openId?.toUpperCase();
  const openedTask = tasks?.find((task) => task.display_id.toUpperCase() === opened);

  useEffect(() => {
    rememberListState(prefix, { group, done, ...(ai !== undefined && { ai, q }) });
  }, [prefix, group, done, ai, q]);

  // A filter that names categories already shows finished tasks, so their
  // groups and rows are shown as if the toggle were on.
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
  const selection = useSelection(flat, {
    urlId: openId !== undefined ? (openedTask?.id ?? null) : null,
  });
  const { selectedId } = selection;
  const checked = useChecked(flat);
  // One ticked row is just a mark: the keys keep acting on the current row
  // until a second one makes it a set.
  const bulk = checked.tasks.length >= 2;
  const baseGroups = useMemo(
    () =>
      tasks === undefined ? [] : groupTasks(tasks, group, groupLookups, { showDone, selectedId }),
    [tasks, group, groupLookups, showDone, selectedId],
  );
  const [creating, setCreating] = useState<{ groupKey: string; sheet: boolean } | null>(null);
  // Priority mode hides empty groups, so with nothing listed there is no
  // header to create under; "No priority" is rendered on demand.
  const groups = useMemo(
    () =>
      creating !== null && !baseGroups.some((candidate) => candidate.key === creating.groupKey)
        ? [...baseGroups, noPriorityGroup]
        : baseGroups,
    [baseGroups, creating],
  );
  const creatingGroup = groups.find((candidate) => candidate.key === creating?.groupKey);

  const createTask = useCreateTask(prefix);
  const unsent = useUnsentTasks(prefix);
  const detailOpen = openId !== undefined;

  const updateTask = useUpdateTask(prefix);
  const updateUndoable = useUndoableUpdate(prefix);
  const moveTask = useMoveTask(prefix);
  // Reports once for the whole set instead of once per task.
  const bulkUpdate = useUpdateTask(prefix, { quiet: true });
  const [bulkOpen, setBulkOpen] = useState<BulkField | null>(null);
  const [editing, setEditing] = useState<{ id: string; field: RowEdit } | null>(null);
  const popoverLookups = useMemo(
    () => ({
      statuses: lookups.statuses ?? [],
      types: lookups.types ?? [],
      milestones: lookups.milestones ?? [],
    }),
    [lookups.statuses, lookups.types, lookups.milestones],
  );

  const filterLookups = useMemo(
    () => ({
      labels: (lookups.labels ?? []).map((item) => item.name),
      statuses: (lookups.statuses ?? []).map((item) => item.name),
      types: (lookups.types ?? []).map((item) => item.name),
      milestones: (lookups.milestones ?? []).map((item) => item.name),
    }),
    [lookups.labels, lookups.statuses, lookups.types, lookups.milestones],
  );

  // Editing a row also selects it, without opening the detail.
  function onEdit(id: string, edit: RowEdit | null) {
    if (edit === null) {
      setEditing(null);
      return;
    }
    selection.select(id);
    setEditing({ id, field: edit });
  }

  function onPick(task: Task, field: PopoverField, value: string | null) {
    const current = {
      priority: task.priority,
      status: task.status_name,
      type: task.type_name,
      milestone: task.milestone_name,
    }[field];
    if (value === current) return;
    const patch: UpdateTaskInput = {};
    if (field === "priority") {
      if (value === null) patch.clear_priority = true;
      else patch.priority = value;
    } else if (field === "milestone") {
      if (value === null) patch.clear_milestone = true;
      else patch.milestone = value;
    } else if (value !== null) {
      patch[field] = value;
    }
    updateUndoable(task, patch);
  }

  // Sends one PATCH per task, so each keeps its optimistic update, its offline
  // queue entry and its own conflict check. There is no transaction across
  // them: the ones that went through stay, and the failures are named.
  async function applyBulk(patchFor: (task: Task) => UpdateTaskInput | null) {
    const jobs = checked.tasks.flatMap((task) => {
      const patch = patchFor(task);
      return patch === null ? [] : [{ task, patch }];
    });
    if (jobs.length === 0) return;
    const results = await Promise.allSettled(
      jobs.map(({ task, patch }) => bulkUpdate.mutateAsync({ id: task.display_id, patch })),
    );
    const failed = results.flatMap((result, index) => {
      const job = jobs[index];
      if (result.status !== "rejected" || !job) return [];
      // The owner is asked about this one and the write is sent again by the
      // mutation itself, so it is not a failure of the set.
      if (
        result.reason instanceof ApiError &&
        result.reason.status === 409 &&
        result.reason.detail.includes("stop_sessions")
      ) {
        return [];
      }
      return [`${job.task.display_id} (${errorMessage(result.reason)})`];
    });
    if (failed.length > 0) {
      toast.error(
        `Could not update ${failed.length} of ${jobs.length} tasks: ${failed.join(", ")}`,
      );
    } else if (results.every((result) => result.status === "fulfilled" && result.value === null)) {
      toast.info(queuedMessage);
    }
    // Only the writes the server took can be undone; null is the offline queue.
    const done = results.flatMap((result, index) => {
      const job = jobs[index];
      if (result.status !== "fulfilled" || result.value === null || !job) return [];
      const back = planUndo(job.task, job.patch)?.patch;
      if (!back) return [];
      return [{ id: job.task.display_id, patch: back, updatedAt: result.value.updated_at }];
    });
    if (done.length === 0) return;
    showUndoToast(`Updated ${done.length} tasks`, () => void undoBulk(done));
  }

  async function undoBulk(done: { id: string; patch: UpdateTaskInput; updatedAt: string }[]) {
    // expected_updated_at stops the write for a task changed elsewhere since.
    const results = await Promise.allSettled(
      done.map(({ id, patch, updatedAt }) =>
        bulkUpdate.mutateAsync({ id, patch: { ...patch, expected_updated_at: updatedAt } }),
      ),
    );
    const failed = results.flatMap((result, index) =>
      result.status === "rejected" && done[index]
        ? [`${done[index].id} (${errorMessage(result.reason)})`]
        : [],
    );
    if (failed.length > 0) {
      toast.error(`Could not undo ${failed.length} of ${done.length} tasks: ${failed.join(", ")}`);
    }
  }

  function onBulkPick(field: PopoverField, value: string | null) {
    void applyBulk((task) => {
      const patch: UpdateTaskInput = {};
      const current = {
        priority: task.priority,
        status: task.status_name,
        type: task.type_name,
        milestone: task.milestone_name,
      }[field];
      if (value === current) return null;
      if (field === "priority") {
        if (value === null) patch.clear_priority = true;
        else patch.priority = value;
      } else if (field === "milestone") {
        if (value === null) patch.clear_milestone = true;
        else patch.milestone = value;
      } else if (value !== null) {
        patch[field] = value;
      }
      return patch;
    });
  }

  function onBulkLabel(mode: LabelMode, name: string) {
    const same = (a: string) => a.toLowerCase() === name.toLowerCase();
    void applyBulk((task) => {
      const names = (task.labels ?? []).map((label) => label.name);
      const has = names.some(same);
      if (mode === "add") return has ? null : { labels: [...names, name] };
      return has ? { labels: names.filter((existing) => !same(existing)) } : null;
    });
  }

  // x ticks the current row; shift+click and shift+checkbox tick a range from
  // the last ticked row to this one.
  function onCheck(id: string, range: boolean) {
    if (range) checked.range(id, selectedId);
    else checked.toggle(id);
    selection.select(id);
  }

  // p s t m act on the whole set once there is one, else on the current row.
  function startFieldEdit(field: PopoverField) {
    if (bulk) setBulkOpen(field);
    else startEdit(field);
  }

  function onRename(task: Task, title: string) {
    updateTask.mutate({ id: task.display_id, patch: { title } });
  }

  // Rank moves stay inside the group the row is shown in, so the neighbor is
  // the visible one; at the edge there is nothing to move past.
  function moveSelected(direction: "up" | "down" | "top" | "bottom") {
    const group = groups.find((candidate) => candidate.tasks.some((t) => t.id === selectedId));
    const index = group?.tasks.findIndex((t) => t.id === selectedId) ?? -1;
    const current = group?.tasks[index];
    if (!group || !current) return;
    const prev = group.tasks[index - 1];
    const next = group.tasks[index + 1];
    if (direction === "up" && prev) {
      moveTask.mutate({ id: current.display_id, move: { before: prev.display_id } });
    } else if (direction === "down" && next) {
      moveTask.mutate({ id: current.display_id, move: { after: next.display_id } });
    } else if (direction === "top" && prev) {
      moveTask.mutate({ id: current.display_id, move: { position: "top" } });
    } else if (direction === "bottom" && next) {
      moveTask.mutate({ id: current.display_id, move: { position: "bottom" } });
    }
  }

  function onDrop(request: Exclude<DropRequest, null>) {
    if (request.kind === "move") moveTask.mutate({ id: request.id, move: request.move });
    else {
      const task = tasks?.find((candidate) => candidate.display_id === request.id);
      if (task) updateUndoable(task, request.patch);
      else updateTask.mutate({ id: request.id, patch: request.patch });
    }
  }

  function open(id: string | null) {
    const task = tasks?.find((candidate) => candidate.id === id);
    if (!task) return;
    selection.select(task.id);
    if (viewport !== "desktop" && detail === undefined) listScroll.current = window.scrollY;
    void navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix, id: task.display_id },
      search: true,
    });
  }

  // Enter and a double click open a row; on the row whose detail is already
  // open they go on into its description, so the keys alone reach the field.
  function activate(id: string | null) {
    if (detailOpen && (id === null || id === openedTask?.id)) focusDetailField("body");
    else open(id);
  }

  // With the detail open, the detail follows the selection.
  function moveTo(id: string | null) {
    if (detailOpen && id !== null && id !== openedTask?.id) open(id);
  }

  function onSelect(id: string) {
    selection.select(id);
    // A phone has no Enter key: tapping a row is how the detail page opens.
    if (viewport === "phone") open(id);
    else moveTo(id);
  }

  const selectedTask = flat.find((task) => task.id === selectedId);
  const agent = useAgentStart(prefix, selectedTask);
  const bulkAgent = useBulkAgentStart(prefix, checked.tasks, checked.remove);

  function startEdit(field: RowEdit) {
    if (selectedTask) setEditing({ id: selectedTask.id, field });
  }

  // The selected task's group, else the first visible group, else (an empty
  // priority list) the on-demand "No priority" group.
  function startCreate(target?: Group) {
    if (tasks === undefined || creatingGroup !== undefined) return;
    const chosen =
      target ??
      baseGroups.find((candidate) => candidate.tasks.some((t) => t.id === selectedId)) ??
      baseGroups[0] ??
      noPriorityGroup;
    // A phone has no room for a row between the others, so it gets a sheet.
    const sheet = viewport === "phone";
    setCreating({ groupKey: chosen.key, sheet });
  }

  // The palette's "New task" may arrive before the tasks have loaded, so the
  // request is kept until the list can act on it. The state is set while
  // rendering (as `shown` is above) and the effect only clears the flag.
  const createRequested = useCreateRequested();
  const canCreate = tasks !== undefined && !lookups.isPending;
  if (createRequested && canCreate) startCreate();
  useEffect(() => {
    if (createRequested && canCreate) takeCreateRequest();
  }, [createRequested, canCreate]);

  async function createIn(target: Group, title: string) {
    const input: CreateTaskInput = { title, position: "top" };
    const { priority, status, milestone } = target.field;
    if (priority) input.priority = priority;
    if (status) input.status = status;
    if (milestone) input.milestone = milestone;
    try {
      const created = await createTask.mutateAsync(input);
      // Selected, not opened: the next keys keep working on the list.
      // null: queued while offline, so there is no row to select yet.
      if (created !== null) selection.select(created.id);
      setCreating(null);
    } catch {
      // The mutation already reported it; the row stays so the title is kept.
    }
  }

  // Below 1024px there is no room for the detail beside the list, so it takes
  // the list's place. The list is unmounted, not just hidden, so its rows and
  // the "+" are out of the accessibility tree too.
  const detailReplacesList = detail !== undefined && viewport !== "desktop";
  // Full screen (desktop only, the owner's per-browser choice, toggled from the
  // detail) also unmounts the list, for the same reasons. It leaves the saved
  // width alone, so turning it off brings the pane back as it was.
  const { detailFullscreen } = usePreferences();
  const detailFullscreenOn = detail !== undefined && viewport === "desktop" && detailFullscreen;
  const listHidden = detailReplacesList || detailFullscreenOn;

  useLayoutEffect(() => {
    if (detailReplacesList || listScroll.current === null) return;
    window.scrollTo(0, listScroll.current);
    listScroll.current = null;
  }, [detailReplacesList]);

  // The pane keeps its scroll across tasks, so a newly opened one would start
  // where the last one was left.
  const detailPane = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    detailPane.current?.scrollTo?.(0, 0);
  }, [openId]);

  // Desktop only (the divider is hidden below 1024px). null is the default,
  // half of the window.
  const page = useRef<HTMLDivElement>(null);
  const [detailWidth, setDetailWidth] = useState<number | null>(storedDetailWidth);
  const dragged = useRef<number | null>(null);
  const containerWidth = () => page.current?.getBoundingClientRect().width;
  const resizeDetail = (width: number | null) => {
    const next = width === null ? null : clampDetailWidth(width, containerWidth());
    setDetailWidth(next);
    rememberDetailWidth(next);
  };
  const currentDetailWidth = () =>
    detailPane.current?.getBoundingClientRect().width ?? detailMinWidth;
  const endDrag = (event: PointerEvent<HTMLDivElement>) => {
    event.currentTarget.releasePointerCapture?.(event.pointerId);
    if (dragged.current === null) return;
    rememberDetailWidth(dragged.current);
    dragged.current = null;
  };

  // "global" keeps the list keys alive under the detail pane's scope, which is
  // pushed above this one; a popover or dialog suppresses them by focus.
  useShortcuts([
    // The row keys edit rows on screen. While the detail replaces the list
    // there are none, and the edit would pop open once the detail closes.
    ...(listHidden
      ? []
      : [
          { keys: "c", when: "global" as const, handler: () => startCreate() },
          { keys: "p", when: "global" as const, handler: () => startFieldEdit("priority") },
          { keys: "s", when: "global" as const, handler: () => startFieldEdit("status") },
          { keys: "t", when: "global" as const, handler: () => startFieldEdit("type") },
          { keys: "m", when: "global" as const, handler: () => startFieldEdit("milestone") },
          {
            keys: "x",
            when: "global" as const,
            handler: () => selectedId && onCheck(selectedId, false),
          },
        ]),
    // With the detail open, e edits the title there rather than in the row.
    {
      keys: "e",
      when: "global",
      handler: () => (detailOpen ? focusDetailField("detail-title") : startEdit("title")),
    },
    ...(detailOpen
      ? [{ keys: "r", when: "global" as const, handler: () => focusDetailField("comment") }]
      : // With the detail open "l" belongs to its label picker.
        bulk && !listHidden
        ? [{ keys: "l", when: "global" as const, handler: () => setBulkOpen("labels") }]
        : []),
    { keys: "alt+arrowup", when: "global", handler: () => moveSelected("up") },
    { keys: "alt+arrowdown", when: "global", handler: () => moveSelected("down") },
    { keys: "alt+shift+arrowup", when: "global", handler: () => moveSelected("top") },
    { keys: "alt+shift+arrowdown", when: "global", handler: () => moveSelected("bottom") },
    { keys: "j", when: "global", handler: () => moveTo(selection.next()) },
    { keys: "arrowdown", when: "global", handler: () => moveTo(selection.next()) },
    { keys: "k", when: "global", handler: () => moveTo(selection.prev()) },
    { keys: "arrowup", when: "global", handler: () => moveTo(selection.prev()) },
    { keys: "enter", when: "global", handler: () => activate(selectedId) },
    {
      keys: "escape",
      when: "global",
      handler: () => {
        // A set of ticked rows is dropped before anything else is closed.
        if (checked.tasks.length > 0) {
          checked.clear();
          return;
        }
        if (detailOpen) {
          void navigate({ to: "/p/$prefix", params: { prefix }, search: true, resetScroll: false });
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
      when: "global",
      handler: () => {
        document.querySelector<HTMLElement>('[data-shortcut="filter"]')?.focus();
      },
    },
    {
      keys: "h",
      when: "global",
      handler: () => {
        if (!doneDisabled) onSearchChange({ done: !done });
      },
    },
    { keys: "g p", when: "global", handler: () => onSearchChange({ group: "priority" }) },
    { keys: "g s", when: "global", handler: () => onSearchChange({ group: "status" }) },
    { keys: "g m", when: "global", handler: () => onSearchChange({ group: "milestone" }) },
    // With the detail open it owns "y" (the opened task may not be in this
    // list at all), and the first matching binding wins.
    ...(detailOpen
      ? []
      : [
          {
            keys: "y",
            when: "global" as const,
            handler: () => {
              if (selectedTask) void copyText(selectedTask.display_id);
            },
          },
          {
            keys: "shift+a",
            when: "global" as const,
            // Like p s t m l, the key acts on the set once there is one.
            handler: bulk ? bulkAgent.request : agent.request,
          },
        ]),
  ]);

  const checkedIds = useMemo(() => new Set(checked.tasks.map((task) => task.id)), [checked.tasks]);

  const filterRejected =
    tasksQuery.error instanceof ApiError &&
    (tasksQuery.error.status === 400 || tasksQuery.error.status === 422);

  let body: ReactNode;
  if (tasks !== undefined && !lookups.isPending) {
    body = (
      <TaskList
        prefix={prefix}
        tasks={tasks}
        empty={
          // "No tasks yet." would contradict the unsent rows above it.
          unsent.length > 0 && q.trim() === "" && hiddenFinished === 0 && picks === undefined ? (
            <></>
          ) : (
            <EmptyTasks
              filtered={q.trim() !== ""}
              hiddenFinished={hiddenFinished}
              aiPicks={picks !== undefined}
              phone={viewport === "phone"}
              onClearFilter={() => onSearchChange({ q: "" })}
              onShowFinished={() => onSearchChange({ done: true })}
              onCloseAI={closeAISearch}
              onNewTask={() => startCreate()}
            />
          )
        }
        groups={groups}
        selectedId={selectedId}
        refining={refining}
        rowExtra={rowExtra}
        editing={editing}
        lookups={popoverLookups}
        onSelect={onSelect}
        onOpen={activate}
        onEdit={onEdit}
        onPick={onPick}
        onRename={onRename}
        checkedIds={checkedIds}
        onCheck={onCheck}
        creatingIn={creating?.sheet ? null : (creatingGroup?.key ?? null)}
        onAdd={startCreate}
        onCreate={createIn}
        onCancelCreate={() => setCreating(null)}
        onDragStart={(id) => selection.select(id)}
        onDrop={onDrop}
      />
    );
  } else if (tasksQuery.isError) {
    // A rejected filter is explained next to the field; anything else here.
    body = filterRejected ? null : <p className={styles.message}>Could not load tasks.</p>;
  } else {
    body = <Skeleton />;
  }

  return (
    <div
      ref={page}
      className={styles.page}
      data-detail={detail !== undefined || undefined}
      data-fullscreen={detailFullscreenOn || undefined}
      style={
        detailWidth === null
          ? undefined
          : ({ "--detail-width": `${detailWidth}px` } as CSSProperties)
      }
    >
      {!listHidden && (
        <section className={styles.listPane} aria-label="Task list">
          <h1 className={styles.visuallyHidden}>Tasks</h1>
          <TaskListToolbar
            q={q}
            group={group}
            done={done}
            doneDisabled={doneDisabled}
            count={tasks?.length}
            hiddenFinished={hiddenFinished}
            aiPicked={picks !== undefined}
            error={tasksQuery.error}
            lookups={filterLookups}
            onChange={onSearchChange}
            aiOpen={aiShown}
            onAiSearch={() => (aiShown ? closeAISearch() : setAiOpenIn(prefix))}
          />
          {aiShown && (
            <AISearchRow
              key={ai ?? "new"}
              prefix={prefix}
              searchId={ai}
              onStarted={(id) => onSearchChange({ ai: id })}
              onApplyQuery={(next) => onSearchChange({ q: next })}
              onClose={closeAISearch}
            />
          )}
          <SavedFilters
            q={q}
            onApply={(next) => onSearchChange({ q: next })}
            onAiSearch={runSavedAISearch}
            aiFilterId={aiSearch?.saved_filter_id || undefined}
            aiShown={ai !== undefined}
          />
          {bulk && (
            <BulkBar
              tasks={checked.tasks}
              lookups={popoverLookups}
              labels={lookups.labels ?? []}
              open={bulkOpen}
              onOpenChange={setBulkOpen}
              onPick={onBulkPick}
              onLabel={onBulkLabel}
              onStartAgents={bulkAgent.request}
              onClear={checked.clear}
            />
          )}
          <UnsentTasks entries={unsent} />
          {body}
          {isInbox && tasks !== undefined && <SortedRecently prefix={prefix} />}
          {tasks !== undefined && <AskFab prefix={prefix} stacked />}
          {tasks !== undefined && (
            <button
              type="button"
              className={styles.fab}
              // Toast.module.css moves toasts above it.
              data-fab=""
              aria-label="New task"
              onClick={() => startCreate()}
            >
              <Plus size={22} aria-hidden />
            </button>
          )}
          {creating?.sheet && creatingGroup && (
            <NewTaskSheet
              groupLabel={creatingGroup.label}
              onSubmit={(title) => createIn(creatingGroup, title)}
              onCancel={() => setCreating(null)}
            />
          )}
        </section>
      )}
      {detail !== undefined && !detailFullscreenOn && (
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize detail pane"
          aria-valuemin={detailMinWidth}
          aria-valuemax={detailMaxWidth}
          // Unknown while the width follows the window (the default).
          aria-valuenow={detailWidth ?? undefined}
          tabIndex={0}
          className={styles.resizer}
          title="Drag to resize, double-click to reset"
          onDoubleClick={() => resizeDetail(null)}
          onPointerDown={(event) => {
            event.preventDefault();
            event.currentTarget.setPointerCapture?.(event.pointerId);
          }}
          onPointerMove={(event) => {
            if (!event.currentTarget.hasPointerCapture?.(event.pointerId)) return;
            const right = page.current?.getBoundingClientRect().right ?? window.innerWidth;
            const width = clampDetailWidth(right - event.clientX, containerWidth());
            dragged.current = width;
            setDetailWidth(width);
          }}
          // Persist from the ref, not from state: the last move may not be
          // rendered yet. A cancelled drag keeps what was dragged.
          onPointerUp={endDrag}
          onPointerCancel={endDrag}
          onKeyDown={(event) => {
            // Moving the divider left widens the pane.
            const from = detailWidth ?? currentDetailWidth();
            const next =
              event.key === "ArrowLeft"
                ? from + (event.shiftKey ? 8 : 1) * detailKeyStep
                : event.key === "ArrowRight"
                  ? from - (event.shiftKey ? 8 : 1) * detailKeyStep
                  : event.key === "Home"
                    ? detailMinWidth
                    : event.key === "End"
                      ? detailMaxWidth
                      : null;
            if (next === null) return;
            event.preventDefault();
            resizeDetail(next);
          }}
        />
      )}
      {detail !== undefined && (
        <div ref={detailPane} className={styles.detailPane}>
          {detail}
        </div>
      )}
      {agent.dialog}
      {bulkAgent.dialog}
    </div>
  );
}
