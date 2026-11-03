import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { queryKeys, useAgentJobs } from "../../api/queries";
import type { AgentJob } from "../../api/types";
import { toast } from "../../components/Toast";

function outcome(job: AgentJob): void {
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

// Tells the owner how a finish or start ended and refreshes what it changed. A job is
// announced only when it was seen running and then ended: the first load is
// history, and an older job that ended while the task was closed already
// reached the owner as a push.
export function useFinishJobWatch(taskId: string) {
  const qc = useQueryClient();
  const jobs = useAgentJobs(taskId).data;
  const seen = useRef<Map<string, string> | null>(null);
  useEffect(() => {
    if (jobs === undefined) return;
    const before = seen.current;
    seen.current = new Map(jobs.map((job) => [job.id, job.state]));
    if (before === null) return;
    const ended = jobs.filter((job) => before.get(job.id) === "running" && job.state !== "running");
    if (ended.length === 0) return;
    for (const job of ended) outcome(job);
    void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
    void qc.invalidateQueries({ queryKey: ["tasks"] });
    void qc.invalidateQueries({ queryKey: queryKeys.agentJobs(taskId) });
  }, [qc, taskId, jobs]);
}
