import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { queryKeys, useAgentJobs } from "../../api/queries";
import { isOwnFinishJob } from "../../api/finishJobs";
import { outcome, useOpenJobTask } from "./jobOutcome";

// Tells the owner how a finish or start ended and refreshes what it changed. A job is
// announced only when it was seen running and then ended: the first load is
// history, and an older job that ended while the task was closed already
// reached the owner as a push.
export function useFinishJobWatch(taskId: string) {
  const qc = useQueryClient();
  const openTask = useOpenJobTask();
  const jobs = useAgentJobs(taskId).data;
  const seen = useRef<Map<string, string> | null>(null);
  useEffect(() => {
    if (jobs === undefined) return;
    const before = seen.current;
    seen.current = new Map(jobs.map((job) => [job.id, job.state]));
    if (before === null) return;
    // A start can fail before the first refetch ever shows it running, so a
    // failed start that was not in the previous load counts as ended too.
    const ended = jobs.filter(
      (job) =>
        (before.get(job.id) === "running" && job.state !== "running") ||
        (!before.has(job.id) && job.kind === "start" && job.state === "failed"),
    );
    if (ended.length === 0) return;
    // A finish started from this tab is announced by the app-wide alert.
    for (const job of ended)
      if (!(job.kind === "finish" && isOwnFinishJob(job.id))) outcome(job, openTask(job));
    void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
    void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
    void qc.invalidateQueries({ queryKey: queryKeys.agentJobs(taskId) });
  }, [qc, taskId, jobs, openTask]);
}
