import { useState } from "react";
import { useAgentJobs, useAgentStatus } from "../../api/queries";
import type { AgentSession } from "../../api/types";
import { useOnline } from "../../lib/online";
import { FinishDialog } from "./FinishDialog";
import styles from "./FinishFailedBanner.module.css";

// Shown while the newest finish failed and nothing has run on the task since:
// no later job, and no session created after the job ended (a new session
// means the owner moved on, and the failure is history).
export function FinishFailedBanner({
  taskId,
  sessions,
}: {
  taskId: string;
  sessions: ReadonlyArray<Pick<AgentSession, "created_at" | "runner_id" | "state">>;
}) {
  const jobs = useAgentJobs(taskId).data;
  const [open, setOpen] = useState(false);
  const online = useOnline();
  const status = useAgentStatus();
  // The same condition as the toolbar's Merge and finish button: finishing runs
  // gh and git and needs the server token.
  const canMerge = online && status.data?.finish_available !== false;
  // A start job has its own outcome (toast, session state), not this banner.
  const newest = jobs?.find((job) => job.kind === "finish");
  if (newest === undefined || newest.state !== "failed") return null;
  const endedAt = Date.parse(newest.finished_at ?? newest.created_at);
  if (sessions.some((session) => Date.parse(session.created_at) > endedAt)) return null;
  return (
    <div className={styles.banner} role="alert">
      <span className={styles.text}>Finish failed: {newest.error}</span>
      {canMerge && (
        <button type="button" className={styles.button} onClick={() => setOpen(true)}>
          Merge and finish
        </button>
      )}
      {open && <FinishDialog taskId={taskId} sessions={sessions} onClose={() => setOpen(false)} />}
    </div>
  );
}
