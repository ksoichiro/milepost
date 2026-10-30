import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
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

const key = (id: string) => id.toUpperCase();

export function trackStarted(id: string): void {
  tracked.add(key(id));
}

export function useRefineCompletionAlerts(): void {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const running = useRefineStatus().data?.running;
  const previous = useRef<Running[]>([]);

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
      const outcome = newest?.state === "succeeded" ? "refined" : "refine failed";
      const text = `${run.display_id} ${outcome}`;
      const open = () =>
        void navigate({
          to: "/p/$prefix/tasks/$id",
          params: { prefix: run.project_prefix, id: run.display_id },
          search: true,
        });
      // Sticky: a run takes a minute or more, and the owner is usually busy
      // elsewhere by the time it ends. A toast that times out would leave no
      // way back to the task.
      if (showToast) toast.info(text, { sticky: true, action: { label: "Open", onClick: open } });
      if (showNotification) {
        // Tagged by run, so every open tab announcing it yields one notification.
        const shown = notify(text, { body: run.title, tag: run.refinement_id });
        if (shown !== null) {
          shown.onclick = () => {
            window.focus();
            shown.close();
            open();
          };
        }
      }
    }
  }, [running, qc, navigate]);
}
