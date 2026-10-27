import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { taskQueryOptions, useRefineStatus } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";

type Running = components["schemas"]["RunningRefinement"];

// Display IDs of runs started from this tab. Only these raise a completion
// toast: a run started elsewhere would otherwise interrupt work here.
const tracked = new Set<string>();

const key = (id: string) => id.toUpperCase();

export function trackStarted(id: string): void {
  tracked.add(key(id));
}

export function useRefineCompletionToasts(): void {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const running = useRefineStatus().data?.running;
  const previous = useRef<Running[]>([]);

  useEffect(() => {
    const current = running ?? [];
    const gone = previous.current.filter(
      (run) =>
        tracked.has(key(run.display_id)) && !current.some((c) => c.display_id === run.display_id),
    );
    previous.current = current;
    for (const run of gone) {
      tracked.delete(key(run.display_id));
      void announce(run);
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
      const outcome = newest?.state === "succeeded" ? "refined" : "refine failed";
      // Sticky: a run takes a minute or more, and the owner is usually busy
      // elsewhere by the time it ends. A toast that times out would leave no
      // way back to the task.
      toast.info(`${run.display_id} ${outcome}`, {
        sticky: true,
        action: {
          label: "Open",
          onClick: () =>
            void navigate({
              to: "/p/$prefix/tasks/$id",
              params: { prefix: run.project_prefix, id: run.display_id },
              search: true,
            }),
        },
      });
    }
  }, [running, qc, navigate]);
}
