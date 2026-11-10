import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { api, ApiError, expectData } from "../../api/client";
import { queryKeys } from "../../api/queries";
import type { InboxSort, Task } from "../../api/types";
import { toast } from "../../components/Toast";

// What the inbox shows for a task's newest sort. A choice is needed when the
// run left the task in the inbox with projects to offer; a run whose task
// left the inbox meanwhile offers nothing.
export type SortView = "running" | "failed" | "choice" | null;

export function sortView(sort: InboxSort | null | undefined): SortView {
  if (!sort) return null;
  if (sort.state === "running") return "running";
  if (sort.state === "failed") return "failed";
  if (
    (sort.outcome === "stayed" || sort.outcome === "refused") &&
    (sort.candidates ?? []).length > 0
  ) {
    return "choice";
  }
  return null;
}

function messageOf(err: unknown): string {
  return err instanceof ApiError ? err.detail : "Could not reach the server.";
}

// Starts a sort. A refusal (one already runs, refine unavailable) is toasted.
export function useStartSort(inbox: string) {
  const queryClient = useQueryClient();
  const [pending, setPending] = useState(false);
  async function start(task: Pick<Task, "display_id">) {
    setPending(true);
    try {
      expectData(
        await api.POST("/api/v1/tasks/{id}/inbox-sorts", {
          params: { path: { id: task.display_id } },
        }),
      );
    } catch (err) {
      toast.error(`Could not sort ${task.display_id}: ${messageOf(err)}`);
    } finally {
      setPending(false);
      void queryClient.invalidateQueries({ queryKey: queryKeys.inboxSorts(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.inboxSort(task.display_id) });
    }
  }
  return { start, pending };
}

// Moves a task to a candidate project and returns it under its new ID, or
// null when the move was refused (the reason is toasted).
export function useMoveToCandidate(inbox: string) {
  const queryClient = useQueryClient();
  const [pending, setPending] = useState(false);
  async function move(task: Pick<Task, "display_id">, project: string) {
    setPending(true);
    try {
      const res = expectData(
        await api.POST("/api/v1/tasks/{id}/project", {
          params: { path: { id: task.display_id } },
          body: { project },
        }),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(res.task.prefix) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.movedOut(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.inboxSorts(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects });
      queryClient.removeQueries({ queryKey: queryKeys.task(task.display_id) });
      toast.info(`Moved ${res.old_display_id} to ${res.task.display_id}`);
      return res.task;
    } catch (err) {
      toast.error(`Could not move ${task.display_id} to ${project}: ${messageOf(err)}`);
      return null;
    } finally {
      setPending(false);
    }
  }
  return { move, pending };
}

// A sort finishes on the server and may rewrite or move its task, which the
// task queries do not poll for. When a sort seen running is no longer, the
// inbox list, its moved-out list and the projects are fetched again. A sort
// whose task moved out of the inbox drops out of the inbox's list instead of
// showing as finished, so a running sort that is gone counts as finished too.
export function useSettleFinishedSorts(
  inbox: string,
  sorts: readonly InboxSort[] | undefined,
  onFinished?: (sort: InboxSort) => void,
) {
  const queryClient = useQueryClient();
  const running = useRef(new Set<string>());
  const finished = useRef(onFinished);
  useEffect(() => {
    finished.current = onFinished;
  });
  useEffect(() => {
    if (sorts === undefined) return;
    const now = new Set<string>();
    const done: InboxSort[] = [];
    for (const sort of sorts) {
      if (sort.state === "running") now.add(sort.id);
      else if (running.current.has(sort.id)) done.push(sort);
    }
    const gone = [...running.current].some((id) => !sorts.some((sort) => sort.id === id));
    if (done.length > 0 || gone) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.movedOut(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects });
    }
    for (const sort of done) finished.current?.(sort);
    running.current = now;
  }, [inbox, sorts, queryClient]);
}
