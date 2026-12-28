import { useNavigate } from "@tanstack/react-router";
import { useCallback } from "react";
import type { AgentJob } from "../../api/types";
import { toast } from "../../components/Toast";

// Tells the owner how a finish or start ended. `open` shows the task's Agent
// tab, where the job history lists what was kept and what failed.
export function outcome(job: AgentJob, open: () => void): void {
  // The request that merges waits for its job and reports the result itself.
  if (job.kind === "merge") return;
  const opts = { action: { label: "Open", onClick: open } };
  if (job.kind === "start") {
    // A start that worked is announced by the session coming up.
    if (job.state === "failed") toast.error(job.error === "" ? "Start failed" : job.error, opts);
    return;
  }
  if (job.state === "failed") {
    toast.error(job.error === "" ? "Finish failed" : job.error, opts);
    return;
  }
  const count = job.merged?.length ?? 0;
  const merged = count > 0 ? `, merged ${count} pull request${count === 1 ? "" : "s"}` : "";
  const keptCount = job.kept_worktrees?.length ?? 0;
  if (keptCount > 0) {
    toast.warning(
      `Finished ${job.display_id}${merged}, ${keptCount} worktree${keptCount === 1 ? "" : "s"} kept`,
      opts,
    );
    return;
  }
  toast.info(`Finished ${job.display_id}${merged}`, opts);
}

// Opens the Agent tab of the task a job belongs to. The job carries the display
// ID but no project prefix, which is the part of the ID before the number.
export function useOpenJobTask(): (job: AgentJob) => () => void {
  const navigate = useNavigate();
  return useCallback(
    (job: AgentJob) => () => {
      const prefix = job.display_id.slice(0, job.display_id.lastIndexOf("-"));
      void navigate({
        to: "/p/$prefix/tasks/$id",
        params: { prefix, id: job.display_id },
        search: (previous: Record<string, unknown>) => ({ ...previous, tab: "agent" }),
      });
    },
    [navigate],
  );
}
