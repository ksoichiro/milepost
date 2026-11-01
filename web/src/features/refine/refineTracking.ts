import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { taskQueryOptions, useRefineStatus } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";

type Running = components["schemas"]["RunningRefinement"];

// Display IDs of runs started from this tab. Only these raise a completion
// toast: a run started elsewhere would otherwise interrupt work here. Every
// run, wherever it started, is announced by the server's Web Push instead.
const tracked = new Set<string>();

const key = (id: string) => id.toUpperCase();

// Toasts raised while the task was not open, by display ID. Opening the task
// later answers them, so they are dismissed then. A success toast may already
// have timed out by then, which dismissing tolerates.
const unattended = new Map<string, number>();

export function trackStarted(id: string): void {
  tracked.add(key(id));
}

export function useRefineCompletionAlerts(): void {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const running = useRefineStatus().data?.running;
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
    if (gone.length > 0) void qc.invalidateQueries({ queryKey: ["tasks"] });
    for (const run of gone) {
      if (tracked.delete(key(run.display_id))) void announce(run);
    }

    async function announce(run: Running) {
      // The run is gone from the status list, so the detail's newest
      // refinement tells whether it worked.
      const detail = await qc
        .fetchQuery({ ...taskQueryOptions(run.display_id), staleTime: 0 })
        .catch(() => undefined);
      if (detail === undefined) return;
      const newest = [...(detail.refinements ?? [])].sort((a, b) =>
        b.started_at.localeCompare(a.started_at),
      )[0];
      const outcome =
        newest?.state === "succeeded"
          ? newest.auto_applied
            ? "refined and applied"
            : "refined"
          : "refine failed";
      const text = `${run.display_id} ${outcome}`;
      const open = () =>
        void navigate({
          to: "/p/$prefix/tasks/$id",
          params: { prefix: run.project_prefix, id: run.display_id },
          search: true,
        });
      // The owner is already looking at the task, so the toast has nothing
      // to add after a moment. The toast of a success times out anyway, since
      // the task row's Sparkle marker keeps showing that a result waits for
      // review. A failure has no marker in the list, so its toast stays until
      // the owner acts.
      const attended =
        openRef.current !== undefined && key(openRef.current) === key(run.display_id);
      const failed = outcome === "refine failed";
      const toastId = toast.info(text, {
        sticky: !attended && failed,
        action: { label: "Open", onClick: open },
      });
      if (!attended) unattended.set(key(run.display_id), toastId);
    }
  }, [running, qc, navigate]);
}
