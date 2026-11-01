import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { taskQueryOptions, useRefineStatus } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { notify, refineNotificationsOn } from "../../lib/notifications";

type Running = components["schemas"]["RunningRefinement"];

// Display IDs of runs started from this tab. Only these raise a completion
// toast: a run started elsewhere would otherwise interrupt work here. The
// browser notification, which the owner opts into, covers every run.
const tracked = new Set<string>();

// How long alerts for an open task stay: the same as a toast with a button.
const attendedAlertMs = 10000;

const key = (id: string) => id.toUpperCase();

// Alerts raised while the task was not open, by display ID. Opening the task
// later answers them, so they are dismissed then. A success toast may already
// have timed out by then, which dismissing tolerates.
const unattended = new Map<string, { toastId?: number; shown?: Notification }>();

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
    const alerts = unattended.get(key(openId));
    if (alerts === undefined) return;
    unattended.delete(key(openId));
    if (alerts.toastId !== undefined) toast.dismiss(alerts.toastId);
    alerts.shown?.close();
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
      const showToast = tracked.delete(key(run.display_id));
      const showNotification = refineNotificationsOn();
      if (showToast || showNotification) void announce(run, showToast, showNotification);
    }

    async function announce(run: Running, showToast: boolean, showNotification: boolean) {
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
      // The owner is already looking at the task, so the alerts have nothing
      // to add after a moment. Otherwise the notification stays: a run takes a
      // minute or more, and the owner is usually busy elsewhere by the time it
      // ends. The toast of a success times out anyway, since the task row's
      // Sparkle marker keeps showing that a result waits for review. A failure
      // has no marker in the list, so its toast stays until the owner acts.
      const attended =
        openRef.current !== undefined && key(openRef.current) === key(run.display_id);
      const failed = outcome === "refine failed";
      const alerts: { toastId?: number; shown?: Notification } = {};
      if (showToast) {
        alerts.toastId = toast.info(text, {
          sticky: !attended && failed,
          action: { label: "Open", onClick: open },
        });
      }
      if (showNotification) {
        // Tagged by run, so every open tab announcing it yields one notification.
        const shown = notify(text, { body: run.title, tag: run.refinement_id });
        if (shown !== null) {
          alerts.shown = shown;
          shown.onclick = () => {
            window.focus();
            shown.close();
            open();
          };
          if (attended) setTimeout(() => shown.close(), attendedAlertMs);
        }
      }
      if (!attended) unattended.set(key(run.display_id), alerts);
    }
  }, [running, qc, navigate]);
}
