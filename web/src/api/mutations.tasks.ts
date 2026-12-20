import {
  useMutation,
  useQueryClient,
  type QueryClient,
  type QueryKey,
} from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { toast } from "../components/Toast";
import { isOnline, markNetworkError } from "../lib/online";
import { enqueue, getEntries } from "../offline/queue";
import type { NewEntry } from "../offline/types";
import { ApiError, api, expectData } from "./client";
import { queryKeys } from "./queries";
import { trackStarted, untrackRun } from "./refineRuns";
import { rankBetween } from "./rank";
import type {
  CreateTaskInput,
  Label,
  Milestone,
  MoveInput,
  Status,
  Task,
  TaskDetail,
  TaskType,
  UpdateTaskInput,
} from "./types";

// A write that cannot reach the server fails at once with a toast instead of
// hanging; the UI also disables its triggers, so this catches stray calls.
// Task writes check in onMutate instead, ahead of their optimistic patch.
export function whenOnline<V, R>(fn: (variables: V) => Promise<R>): (variables: V) => Promise<R> {
  return (variables) => {
    if (!isOnline()) return Promise.reject(new ApiError(0, "offline"));
    return fn(variables);
  };
}

export const queuedMessage = "Saved on this device. It will be sent when you are back online";

// Sends the write, or keeps it in the offline queue when the server cannot be
// reached: the app is offline, or the request fails at the network level (the
// connection dropped in a tunnel before the indicator noticed). null means the
// write was queued. A queue that cannot be written is an error, never a silent
// loss.
//
// Writes keep their order: while the queue holds a waiting entry (or one for
// the same task that needs the owner), a new write joins the queue instead of
// overtaking it, even if the connection is back. The flush sends them all.
// The queue callback learns whether the live attempt may have reached the
// server, so a creation or comment is looked up before it is sent again.
export async function sendOrQueue<R>(
  send: () => Promise<R>,
  queue: (maybeSent: boolean) => Promise<unknown>,
  taskId?: string,
): Promise<R | null> {
  let maybeSent = false;
  const entries = getEntries();
  // A task with an entry that waits for the owner holds its later entries back
  // (replay.ts), so those must not hold back writes to other tasks.
  const held = new Set(
    entries.flatMap((entry) =>
      entry.state !== "pending" && entry.kind !== "create" ? [entry.taskId.toUpperCase()] : [],
    ),
  );
  const behind = entries.some(
    (entry) =>
      (entry.state === "pending" &&
        (entry.kind === "create" || !held.has(entry.taskId.toUpperCase()))) ||
      (taskId !== undefined &&
        entry.kind !== "create" &&
        entry.taskId.toUpperCase() === taskId.toUpperCase()),
  );
  if (isOnline() && !behind) {
    try {
      return await send();
    } catch (error) {
      if (!(error instanceof TypeError)) throw error;
      markNetworkError();
      maybeSent = true;
    }
  }
  try {
    await queue(maybeSent);
  } catch {
    throw new Error("Could not save the change on this device");
  }
  return null;
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.status === 0 ? "You are offline" : error.detail;
  return error instanceof Error ? error.message : "Request failed";
}

// The API takes display IDs case-insensitively, and so does the cache lookup.
function sameTask(task: Pick<Task, "display_id">, id: string): boolean {
  return task.display_id.toUpperCase() === id.toUpperCase();
}

type Snapshot = {
  lists: [QueryKey, Task[] | undefined][];
  detail: TaskDetail | undefined;
};

async function snapshot(qc: QueryClient, prefix: string, id: string): Promise<Snapshot> {
  const listKey = queryKeys.tasksPrefix(prefix);
  const detailKey = queryKeys.task(id);
  // An in-flight refetch would land after the optimistic write and undo it.
  await Promise.all([
    qc.cancelQueries({ queryKey: listKey }),
    qc.cancelQueries({ queryKey: detailKey }),
  ]);
  return {
    lists: qc.getQueriesData<Task[]>({ queryKey: listKey }),
    detail: qc.getQueryData<TaskDetail>(detailKey),
  };
}

function changedFields(before: Task | undefined, after: Task | undefined): Partial<Task> {
  const changed: Record<string, unknown> = {};
  if (before === undefined || after === undefined) return changed as Partial<Task>;
  for (const key of Object.keys(after) as (keyof Task)[]) {
    if (JSON.stringify(before[key]) !== JSON.stringify(after[key])) changed[key] = after[key];
  }
  return changed as Partial<Task>;
}

function queueContext(
  qc: QueryClient,
  prefix: string,
  id: string,
  saved: Snapshot | undefined,
): QueueContext {
  const listRow = (lists: [QueryKey, Task[] | undefined][] | undefined) =>
    lists?.flatMap(([, tasks]) => tasks ?? []).find((task) => sameTask(task, id));
  const beforeList = listRow(saved?.lists);
  const beforeDetail = saved?.detail;
  const afterList = listRow(qc.getQueriesData<Task[]>({ queryKey: queryKeys.tasksPrefix(prefix) }));
  const afterDetail = qc.getQueryData<TaskDetail>(queryKeys.task(id));
  return {
    baseUpdatedAt: (beforeDetail ?? beforeList)?.updated_at ?? null,
    view: {
      ...changedFields(beforeDetail, afterDetail),
      ...changedFields(beforeList, afterList),
    },
  };
}

function restore(qc: QueryClient, id: string, saved: Snapshot | undefined): void {
  if (saved === undefined) return;
  for (const [key, data] of saved.lists) qc.setQueryData(key, data);
  if (saved.detail !== undefined) qc.setQueryData(queryKeys.task(id), saved.detail);
}

function mapLists(qc: QueryClient, prefix: string, fn: (tasks: Task[]) => Task[]): void {
  qc.setQueriesData<Task[]>({ queryKey: queryKeys.tasksPrefix(prefix) }, (tasks) =>
    tasks === undefined ? tasks : fn(tasks),
  );
}

function invalidateTask(qc: QueryClient, prefix: string, id: string): void {
  void qc.invalidateQueries({ queryKey: queryKeys.tasksPrefix(prefix) });
  void qc.invalidateQueries({ queryKey: queryKeys.task(id) });
}

export type WriteOptions = {
  // For autosave editors, which report failures themselves: a toast's Retry
  // would replay the text it failed with, even after newer text was saved.
  quiet?: boolean;
};

type QueueContext = {
  // The task's updated_at when the edit was made (the compare-and-set value).
  baseUpdatedAt: string | null;
  // The cached fields the optimistic patch changed.
  view: Partial<Task>;
};

type Write<V extends { id: string }> = {
  mutationFn(variables: V): Promise<Task>;
  // The queue entry that stands for the write while the server is unreachable.
  queue(variables: V, context: QueueContext): NewEntry;
  // Returns the list as the write will leave it, or the same array if the
  // write has no visible effect on lists.
  optimisticList?(tasks: Task[], variables: V, qc: QueryClient): Task[];
  optimisticDetail?(detail: TaskDetail, variables: V, qc: QueryClient): TaskDetail;
  // For a refusal the owner can overrule: the question to ask and the write to
  // send if the answer is yes. It replaces the error toast.
  confirm?(error: unknown, variables: V): { question: string; again: V } | undefined;
};

// The write path shared by every mutation of an existing task: patch the
// caches at once, put them back and say why if the server refuses, then
// settle on what the server returned and what it holds now.
function useTaskWrite<V extends { id: string }>(
  prefix: string,
  write: Write<V>,
  opts: WriteOptions = {},
) {
  const qc = useQueryClient();
  // onError needs the mutate function that useMutation returns, so the retry
  // reaches it through a ref.
  const mutateRef = useRef<(variables: V) => void>(() => {});
  // What each write's optimistic patch started from, and which writes ended up
  // in the offline queue. A queued write keeps its patch in the caches and
  // triggers no refetch: the queue shows it until it is sent.
  const [snapshots] = useState(() => new WeakMap<object, Snapshot>());
  const [queued] = useState(() => new WeakSet<object>());
  const mutation = useMutation<Task | null, Error, V, Snapshot>({
    retry: false,
    // The default ("online") parks the mutation while the browser is offline,
    // before mutationFn runs, so it would never reach the queue.
    networkMode: "always",
    mutationFn: async (variables) => {
      const result = await sendOrQueue(
        () => write.mutationFn(variables),
        () =>
          enqueue(
            write.queue(
              variables,
              queueContext(qc, prefix, variables.id, snapshots.get(variables)),
            ),
          ),
        variables.id,
      );
      if (result === null) queued.add(variables);
      return result;
    },
    onMutate: async (variables) => {
      const saved = await snapshot(qc, prefix, variables.id);
      snapshots.set(variables, saved);
      const { optimisticList, optimisticDetail } = write;
      if (optimisticList) mapLists(qc, prefix, (tasks) => optimisticList(tasks, variables, qc));
      if (optimisticDetail) {
        qc.setQueryData<TaskDetail>(queryKeys.task(variables.id), (detail) =>
          detail === undefined ? detail : optimisticDetail(detail, variables, qc),
        );
      }
      return saved;
    },
    onError: (error, variables, saved) => {
      restore(qc, variables.id, saved);
      const ask = write.confirm?.(error, variables);
      if (ask) {
        if (window.confirm(ask.question)) mutateRef.current(ask.again);
        return;
      }
      if (opts.quiet) return;
      toast.error(errorMessage(error), { retry: () => mutateRef.current(variables) });
    },
    onSuccess: (task, variables) => {
      if (task === null) {
        if (!opts.quiet) toast.info(queuedMessage);
        return;
      }
      mapLists(qc, prefix, (tasks) =>
        tasks.map((t) =>
          sameTask(t, variables.id) ? { ...task, pr_badges: task.pr_badges ?? t.pr_badges } : t,
        ),
      );
      qc.setQueryData<TaskDetail>(queryKeys.task(variables.id), (detail) =>
        detail === undefined ? detail : { ...detail, ...task },
      );
    },
    onSettled: (_task, _error, variables, saved) => {
      if (saved !== undefined && !queued.has(variables)) invalidateTask(qc, prefix, variables.id);
    },
  });
  const { mutate } = mutation;
  useEffect(() => {
    mutateRef.current = mutate;
  }, [mutate]);
  return mutation;
}

// The patch speaks names (status, type, milestone, parent), the cache holds
// IDs and names, so the optimistic copy is resolved through what is cached.
function changesFor(
  patch: UpdateTaskInput,
  qc: QueryClient,
  prefix: string,
  tasks: Task[],
): Partial<Task> {
  const changes: Partial<Task> = {};
  if (patch.title !== undefined) changes.title = patch.title;
  if (patch.body !== undefined) changes.body = patch.body;
  if (patch.clear_body) changes.body = null;
  if (patch.summary !== undefined) changes.summary = patch.summary.trim();
  if (patch.priority !== undefined) changes.priority = patch.priority;
  if (patch.clear_priority) changes.priority = null;

  const named = <T extends { name: string }>(name: string, list: T[] | undefined) =>
    list?.find((item) => item.name.toLowerCase() === name.toLowerCase());

  if (patch.status !== undefined) {
    const status = named(patch.status, qc.getQueryData<Status[]>(queryKeys.statuses(prefix)));
    if (status) {
      Object.assign(changes, {
        status_id: status.id,
        status_name: status.name,
        status_category: status.category,
      });
    }
  }
  if (patch.type !== undefined) {
    const type = named(patch.type, qc.getQueryData<TaskType[]>(queryKeys.types(prefix)));
    if (type) Object.assign(changes, { type_id: type.id, type_name: type.name });
  }
  if (patch.milestone !== undefined) {
    const milestone = named(
      patch.milestone,
      qc.getQueryData<Milestone[]>(queryKeys.milestones(prefix)),
    );
    if (milestone)
      Object.assign(changes, { milestone_id: milestone.id, milestone_name: milestone.name });
  }
  if (patch.clear_milestone) Object.assign(changes, { milestone_id: null, milestone_name: null });
  if (patch.labels != null) {
    const known = qc.getQueryData<Label[]>(queryKeys.labels(prefix)) ?? [];
    const chosen = patch.labels
      .map((name) => named(name, known))
      .filter((label) => label !== undefined)
      .map(({ id, name, color }) => ({ id, name, color }))
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
    // A name the cache does not know yet (just created) keeps the old chips
    // until the server answers rather than showing a partial list.
    if (chosen.length === patch.labels.length) changes.labels = chosen;
  }
  if (patch.parent !== undefined) {
    const parent = tasks.find((t) => sameTask(t, patch.parent ?? ""));
    if (parent)
      Object.assign(changes, { parent_id: parent.id, parent_display_id: parent.display_id });
  }
  if (patch.clear_parent) Object.assign(changes, { parent_id: null, parent_display_id: null });
  return changes;
}

export type UpdateTaskVariables = { id: string; patch: UpdateTaskInput };

export function useUpdateTask(prefix: string, opts: WriteOptions = {}) {
  return useTaskWrite<UpdateTaskVariables>(
    prefix,
    {
      mutationFn: async ({ id, patch }) =>
        expectData(
          await api.PATCH("/api/v1/tasks/{id}", { params: { path: { id } }, body: patch }),
        ),
      queue: ({ id, patch }, { baseUpdatedAt, view }) => ({
        kind: "update",
        prefix,
        taskId: id,
        patch,
        baseUpdatedAt,
        view,
      }),
      optimisticList: (tasks, { id, patch }, qc) => {
        const changes = changesFor(patch, qc, prefix, tasks);
        const changed = tasks.map((task) => (sameTask(task, id) ? { ...task, ...changes } : task));
        const { before, after, position } = patch;
        if (before === undefined && after === undefined && position === undefined) {
          // The server puts a task whose priority changed at the end of the
          // new priority group; show the same place.
          const was = tasks.find((task) => sameTask(task, id));
          const now = changed.find((task) => sameTask(task, id));
          if (!was || !now || (was.priority ?? null) === (now.priority ?? null)) return changed;
          const last = changed
            .filter((task) => task !== now && (task.priority ?? null) === (now.priority ?? null))
            .sort(compareRank)
            .at(-1);
          return last ? moved(changed, id, { after: last.display_id }) : changed;
        }
        return moved(changed, id, { before, after, position });
      },
      optimisticDetail: (detail, { patch }, qc) => ({
        ...detail,
        ...changesFor(patch, qc, prefix, []),
      }),
      // Closing a task cuts off an agent turn in progress, which the server
      // refuses until the owner confirms (close cleanup design 2.2).
      confirm: (error, { id, patch }) =>
        error instanceof ApiError &&
        error.status === 409 &&
        patch.status !== undefined &&
        !patch.stop_sessions &&
        error.detail.includes("stop_sessions")
          ? {
              question: `An agent turn is in progress on ${id}. Closing the task stops the session and removes its worktree. Close it anyway?`,
              again: { id, patch: { ...patch, stop_sessions: true } },
            }
          : undefined,
    },
    opts,
  );
}

function compareRank(a: Task, b: Task): number {
  return a.rank < b.rank ? -1 : a.rank > b.rank ? 1 : 0;
}

// Places the task where the move asks and gives it a rank that sorts there,
// since the list view orders by rank, not by array position.
function moved(tasks: Task[], id: string, move: MoveInput): Task[] {
  const target = tasks.find((task) => sameTask(task, id));
  if (!target) return tasks;
  const others = tasks.filter((task) => task !== target).sort(compareRank);
  let lo = "";
  let hi: string | null = null;
  if (move.position === "top") {
    hi = others[0]?.rank ?? null;
  } else if (move.position === "bottom") {
    lo = others[others.length - 1]?.rank ?? "";
  } else if (move.before !== undefined) {
    const index = others.findIndex((task) => sameTask(task, move.before ?? ""));
    if (index === -1) return tasks;
    lo = others[index - 1]?.rank ?? "";
    hi = others[index]?.rank ?? null;
  } else if (move.after !== undefined) {
    const index = others.findIndex((task) => sameTask(task, move.after ?? ""));
    if (index === -1) return tasks;
    lo = others[index]?.rank ?? "";
    hi = others[index + 1]?.rank ?? null;
  } else {
    return tasks;
  }
  const placed = { ...target, rank: rankBetween(lo, hi) };
  return tasks.map((task) => (task === target ? placed : task)).sort(compareRank);
}

export type MoveTaskVariables = { id: string; move: MoveInput };

export function useMoveTask(prefix: string) {
  return useTaskWrite<MoveTaskVariables>(prefix, {
    mutationFn: async ({ id, move }) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/move", { params: { path: { id } }, body: move }),
      ),
    queue: ({ id, move }, { view }) => ({ kind: "move", prefix, taskId: id, move, view }),
    optimisticList: (tasks, { id, move }) => moved(tasks, id, move),
  });
}

function useReportedMutation<V, R>(
  mutationFn: (variables: V) => Promise<R>,
  settle: (qc: QueryClient, variables: V) => void,
  // Lets a caller handle a failure itself (open a picker, say) instead of
  // having it toasted as well.
  handled?: (error: Error, variables: V) => boolean,
  opts: WriteOptions = {},
) {
  const qc = useQueryClient();
  const mutateRef = useRef<(variables: V) => void>(() => {});
  const mutation = useMutation<R, Error, V>({
    retry: false,
    mutationFn: whenOnline(mutationFn),
    onError: (error, variables) => {
      if (opts.quiet || handled?.(error, variables)) return;
      toast.error(errorMessage(error), { retry: () => mutateRef.current(variables) });
    },
    onSettled: (_data, _error, variables) => settle(qc, variables),
  });
  const { mutate } = mutation;
  useEffect(() => {
    mutateRef.current = mutate;
  }, [mutate]);
  return mutation;
}

// Like useReportedMutation for a write the offline queue can hold. A queued
// write resolves to null; callers that use the result must handle that.
export function useQueuedMutation<V, R>(
  mutationFn: (variables: V) => Promise<R>,
  queue: (variables: V) => NewEntry | undefined,
  settle: (qc: QueryClient, variables: V) => void,
) {
  const qc = useQueryClient();
  const mutateRef = useRef<(variables: V) => void>(() => {});
  const mutation = useMutation<R | null, Error, V>({
    retry: false,
    // Offline writes go to the queue (see useTaskWrite).
    networkMode: "always",
    mutationFn: (variables) => {
      const entry = queue(variables);
      // Nothing to queue (a comment with images): the plain online path.
      if (entry === undefined) return whenOnline(mutationFn)(variables);
      return sendOrQueue(
        () => mutationFn(variables),
        (maybeSent) => enqueue(maybeSent ? { ...entry, maybeSent } : entry),
        "taskId" in entry ? entry.taskId : undefined,
      );
    },
    onError: (error, variables) => {
      toast.error(errorMessage(error), { retry: () => mutateRef.current(variables) });
    },
    onSuccess: (result) => {
      if (result === null) toast.info(queuedMessage);
    },
    onSettled: (data, error, variables) => {
      if (data === null && !error) return;
      settle(qc, variables);
    },
  });
  const { mutate } = mutation;
  useEffect(() => {
    mutateRef.current = mutate;
  }, [mutate]);
  return mutation;
}

export function useCreateTask(prefix: string) {
  return useQueuedMutation(
    async (input: CreateTaskInput) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/tasks", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (input) => ({ kind: "create", prefix, input }),
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.tasksPrefix(prefix) });
      // The rail shows each project's open task count.
      void qc.invalidateQueries({ queryKey: queryKeys.projects });
    },
  );
}

// Uploads one image for the description or a comment. Not reported as a
// toast: the editor shows the failure on the thumbnail that failed.
export function useUploadTaskImage(id: string) {
  return useReportedMutation(
    async (file: File) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/images", {
          params: { path: { id } },
          // The body is the raw bytes, so the JSON serializer is bypassed.
          body: file as unknown as string,
          bodySerializer: (body) => body as unknown as BodyInit,
          headers: { "Content-Type": "application/octet-stream" },
        }),
      ),
    () => {},
    () => true,
  );
}

export function useAddComment(id: string) {
  return useQueuedMutation(
    async ({ body, imageIds }: { body: string; imageIds?: string[] }) => {
      const result = await api.POST("/api/v1/tasks/{id}/comments", {
        params: { path: { id } },
        body: { body, image_ids: imageIds },
      });
      return expectData(result);
    },
    // Images are uploaded first and cannot be, offline, so a comment with
    // images is not queued.
    ({ body, imageIds }) =>
      imageIds !== undefined && imageIds.length > 0
        ? undefined
        : { kind: "comment", prefix: id.split("-")[0]?.toUpperCase() ?? "", taskId: id, body },
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.task(id) }),
  );
}

export function useUpdateComment(id: string) {
  return useReportedMutation(
    async ({
      commentId,
      body,
      imageIds,
    }: {
      commentId: string;
      body: string;
      imageIds?: string[];
    }) =>
      expectData(
        await api.PATCH("/api/v1/comments/{id}", {
          params: { path: { id: commentId } },
          body: { body, image_ids: imageIds },
        }),
      ),
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.task(id) }),
  );
}

export function useDeleteComment(id: string) {
  return useReportedMutation(
    async (commentId: string) => {
      await api.DELETE("/api/v1/comments/{id}", { params: { path: { id: commentId } } });
    },
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.task(id) }),
  );
}

export function useStartRefine(id: string) {
  return useReportedMutation(
    // The backend is "claude" or "codex"; without one the server default runs.
    async (backend?: "claude" | "codex") => {
      const run = expectData(
        await api.POST("/api/v1/tasks/{id}/refinements", {
          params: { path: { id } },
          body: backend === undefined ? undefined : { backend },
        }),
      );
      // Only this tab's own starts toast on completion. Tracked here rather
      // than in settle, which also runs for a refused start.
      trackStarted(id);
      return run;
    },
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.task(id) });
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
    // Another client started a run first. Settling refetches the task, which
    // then shows that run, so there is nothing to report.
    (error) => error instanceof ApiError && error.status === 409,
  );
}

export type StopRefinementVariables = { id: string; prefix: string; refinementId: string };

// Not bound to one task: the refine indicator stops runs of any task.
export function useStopRefinement() {
  return useReportedMutation(
    async ({ id, refinementId }: StopRefinementVariables) => {
      // The owner stopped it here, so its end raises no toast in this tab.
      untrackRun(id);
      return expectData(
        await api.POST("/api/v1/tasks/{id}/refinements/{rid}/stop", {
          params: { path: { id, rid: refinementId } },
        }),
      );
    },
    (qc, { id, prefix }) => {
      invalidateTask(qc, prefix, id);
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
    // The run ended by itself first. Settling refetches the task, which then
    // shows how it ended, so there is nothing to report.
    (error) => error instanceof ApiError && error.status === 409,
  );
}

export function useApplyRefinement(id: string, prefix: string) {
  return useReportedMutation(
    async (refinementId: string) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/refinements/{rid}/apply", {
          params: { path: { id, rid: refinementId } },
        }),
      ),
    (qc) => {
      invalidateTask(qc, prefix, id);
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
  );
}

export function useDismissRefinement(id: string, prefix: string) {
  return useReportedMutation(
    async (refinementId: string) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/refinements/{rid}/dismiss", {
          params: { path: { id, rid: refinementId } },
        }),
      ),
    (qc) => {
      invalidateTask(qc, prefix, id);
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
  );
}

export function useReviewRefinement(id: string, prefix: string) {
  return useReportedMutation(
    async (refinementId: string) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/refinements/{rid}/review", {
          params: { path: { id, rid: refinementId } },
        }),
      ),
    (qc) => {
      invalidateTask(qc, prefix, id);
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
  );
}

export type LinkVariables = { id: string; other: string; kind?: string };

function settleLinks(qc: QueryClient, { id, other }: LinkVariables) {
  void qc.invalidateQueries({ queryKey: queryKeys.task(id) });
  void qc.invalidateQueries({ queryKey: queryKeys.task(other) });
}

export function useLinkTasks() {
  return useReportedMutation(async ({ id, other, kind }: LinkVariables) => {
    await api.POST("/api/v1/tasks/{id}/relations", {
      params: { path: { id } },
      body: { other, ...(kind !== undefined && { kind }) },
    });
  }, settleLinks);
}

export function useUnlinkTasks() {
  return useReportedMutation(async ({ id, other, kind }: LinkVariables) => {
    await api.DELETE("/api/v1/tasks/{id}/relations/{other}", {
      params: { path: { id, other }, ...(kind !== undefined && { query: { kind } }) },
    });
  }, settleLinks);
}

// A refusal (already running, refine unavailable) is toasted like any write.
export function useStartRelationScan(id: string) {
  return useReportedMutation(
    async () =>
      expectData(await api.POST("/api/v1/tasks/{id}/relation-scans", { params: { path: { id } } })),
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.relationScan(id) }),
  );
}

// Linking creates the relation on the server, so the task is refreshed too.
export function useUpdateRelationCandidate(id: string) {
  return useReportedMutation(
    async ({
      candidateId,
      status,
    }: {
      candidateId: string;
      status: "pending" | "linked" | "dismissed";
    }) =>
      expectData(
        await api.PATCH("/api/v1/relation-candidates/{id}", {
          params: { path: { id: candidateId } },
          body: { status },
        }),
      ),
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.relationScan(id) });
      void qc.invalidateQueries({ queryKey: queryKeys.task(id) });
    },
  );
}

export { useReportedMutation };

// Linking a URL already on the task updates it (200), so a resend is not an
// error. The server starts the GitHub status check itself.
export function useLinkPullRequest() {
  return useReportedMutation(
    async ({ id, url, branch }: { id: string; url: string; branch?: string }) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/pull-requests", {
          params: { path: { id } },
          body: { url, ...(branch !== undefined && branch !== "" && { branch }) },
        }),
      ),
    (qc, { id }) => void qc.invalidateQueries({ queryKey: queryKeys.task(id) }),
  );
}

export function useUnlinkPullRequest() {
  return useReportedMutation(
    async ({ id, prId }: { id: string; prId: string }) => {
      await api.DELETE("/api/v1/tasks/{id}/pull-requests/{pr_id}", {
        params: { path: { id, pr_id: prId } },
      });
    },
    (qc, { id }) => void qc.invalidateQueries({ queryKey: queryKeys.task(id) }),
  );
}

export function useRemoveBranch() {
  return useReportedMutation(
    async ({ id, branchId }: { id: string; branchId: string }) => {
      await api.DELETE("/api/v1/tasks/{id}/branches/{branch_id}", {
        params: { path: { id, branch_id: branchId } },
      });
    },
    (qc, { id }) => void qc.invalidateQueries({ queryKey: queryKeys.task(id) }),
  );
}
