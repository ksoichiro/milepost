import { useQueries, useQueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import { pendingFinishJobs, subscribeFinishJobs, untrackFinishJob } from "../../api/finishJobs";
import { api, expectData } from "../../api/client";
import { jobPollMs, queryKeys } from "../../api/queries";
import { outcome, useOpenJobTask } from "./jobOutcome";

// Announces the outcome of each finish started from this tab, wherever the
// owner is in the app: the task view's own watch only sees the task it shows.
export function useFinishJobAlerts(): void {
  const qc = useQueryClient();
  const openTask = useOpenJobTask();
  const pending = useSyncExternalStore(subscribeFinishJobs, pendingFinishJobs);
  const results = useQueries({
    queries: pending.map((tracked) => ({
      queryKey: queryKeys.agentJob(tracked.id),
      queryFn: async ({ signal }: { signal: AbortSignal }) =>
        expectData(
          await api.GET("/api/v1/agent-jobs/{id}", {
            params: { path: { id: tracked.id } },
            signal,
          }),
        ),
      // An error stops the polling (react-query has retried by then); the
      // effect below gives the job up.
      refetchInterval: (query: { state: { data?: { state: string }; status: string } }) =>
        query.state.status !== "error" &&
        query.state.data?.state !== "succeeded" &&
        query.state.data?.state !== "failed"
          ? jobPollMs
          : false,
    })),
  });

  useEffect(() => {
    results.forEach((result, index) => {
      const job = result.data;
      const tracked = pending[index];
      // The state cannot be read: stop tracking so the task view's watch can
      // still announce the job, rather than polling forever.
      if (result.isError && job === undefined) {
        if (tracked !== undefined) untrackFinishJob(tracked.id, true);
        return;
      }
      if (job === undefined || job.state === "running") return;
      // One announcement per job, however many renders see it ended.
      if (tracked === undefined || !untrackFinishJob(tracked.id)) return;
      outcome(job, openTask(job));
      void qc.invalidateQueries({ queryKey: queryKeys.task(tracked.taskId) });
      void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
      void qc.invalidateQueries({ queryKey: queryKeys.agentJobs(tracked.taskId) });
      // The job removes worktrees, so an open Disk screen is out of date now.
      void qc.invalidateQueries({ queryKey: queryKeys.worktrees });
    });
  }, [results, pending, qc, openTask]);
}
