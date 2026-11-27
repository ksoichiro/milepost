import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { queryKeys, taskQueryOptions, useRefineStatus } from "../../api/queries";
import { trackedRuns, trackStarted, untrackRun } from "../../api/refineRuns";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";

type Running = components["schemas"]["RunningRefinement"];
type Refinement = components["schemas"]["Refinement"];

const key = (id: string) => id.toUpperCase();

// Toasts raised while the task was not open, by display ID. Opening the task
// later answers them, so they are dismissed then. A success toast may already
// have timed out by then, which dismissing tolerates.
const unattended = new Map<string, number>();

export function useRefineCompletionAlerts(): void {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const status = useRefineStatus();
  const running = status.data?.running;
  // Each poll, even one whose list is unchanged: a run that ended before the
  // first poll listed it never shows up as a change in the list.
  const polledAt = status.dataUpdatedAt;
  const previous = useRef<Running[]>([]);
  // From the path: the layout this runs in only sees params down to the
  // project prefix, not the task route's id below it.
  const openId = useRouterState({
    select: (s) => /^\/p\/[^/]+\/tasks\/([^/]+)/.exec(s.location.pathname)?.[1],
  });
  // Read when a run's outcome arrives, which can be long after the effect
  // below captured its closure.
  const openRef = useRef(openId);

  useEffect(() => {
    openRef.current = openId;
    if (openId === undefined) return;
    const toastId = unattended.get(key(openId));
    if (toastId === undefined) return;
    unattended.delete(key(openId));
    toast.dismiss(toastId);
  }, [openId]);

  useEffect(() => {
    const current = running ?? [];
    const gone = previous.current.filter(
      (run) => !current.some((c) => c.display_id === run.display_id),
    );
    previous.current = current;
    // A finished run may leave a proposal waiting, which task rows mark. Every
    // tab refreshes its lists, not only the one that raises the toast.
    if (gone.length > 0) void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
    // Settle every run this tab started that the list no longer holds,
    // including one that ended before any poll listed it.
    for (const id of trackedRuns()) {
      if (!current.some((c) => key(c.display_id) === id)) void settle(id);
    }

    async function settle(id: string) {
      // One settling per run, however many polls arrive meanwhile.
      if (!untrackRun(id)) return;
      // The run is gone from the status list, so the detail's newest
      // refinement tells whether it worked.
      const detail = await qc
        .fetchQuery({ ...taskQueryOptions(id), staleTime: 0 })
        .catch(() => undefined);
      if (detail === undefined) return;
      const newest = [...(detail.refinements ?? [])].sort((a, b) =>
        b.started_at.localeCompare(a.started_at),
      )[0];
      // The list and the task are read separately, so the list can lag behind
      // the task. The run is not over: look again at the next poll.
      if (newest?.state === "running") {
        trackStarted(id);
        return;
      }
      // Stopped by the owner, perhaps from another tab: nothing to announce.
      if (newest === undefined || newest.error_kind === "cancelled") return;
      announce(id, detail.prefix, newest);
    }

    function announce(displayId: string, prefix: string, newest: Refinement) {
      const outcome =
        newest.state === "succeeded"
          ? newest.auto_applied
            ? "refined and applied"
            : "refined"
          : "refine failed";
      const text = `${displayId} ${outcome}`;
      const open = () =>
        void navigate({
          to: "/p/$prefix/tasks/$id",
          params: { prefix, id: displayId },
          search: true,
        });
      // The owner is already looking at the task, so the toast has nothing
      // to add after a moment. The toast of a success times out anyway, since
      // the task row's Sparkle marker keeps showing that a result waits for
      // review. A failure has no marker in the list, so its toast stays until
      // the owner acts.
      const attended = openRef.current !== undefined && key(openRef.current) === key(displayId);
      const failed = outcome === "refine failed";
      const toastId = toast.info(text, {
        sticky: !attended && failed,
        action: { label: "Open", onClick: open },
      });
      if (!attended) unattended.set(key(displayId), toastId);
    }
  }, [running, polledAt, qc, navigate]);
}
