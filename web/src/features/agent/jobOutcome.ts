import type { AgentJob } from "../../api/types";
import { toast } from "../../components/Toast";

// Tells the owner how a finish or start ended.
export function outcome(job: AgentJob): void {
  if (job.kind === "start") {
    // A start that worked is announced by the session coming up.
    if (job.state === "failed") toast.error(job.error === "" ? "Start failed" : job.error);
    return;
  }
  if (job.state === "failed") {
    toast.error(job.error === "" ? "Finish failed" : job.error);
    return;
  }
  const count = job.merged?.length ?? 0;
  const merged = count > 0 ? `, merged ${count} pull request${count === 1 ? "" : "s"}` : "";
  toast.info(`Finished ${job.display_id}${merged}`);
}
