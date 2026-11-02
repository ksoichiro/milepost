import { useAgentJobs } from "../../api/queries";
import type { AgentJob } from "../../api/types";
import styles from "./AgentJobs.module.css";

function mergedText(job: AgentJob): string {
  const count = job.merged?.length ?? 0;
  if (count === 0) return "";
  return `merged ${count} pull request${count === 1 ? "" : "s"}`;
}

function when(job: AgentJob): string {
  return new Date(job.created_at).toLocaleString([], {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

// The finish history of a task, newest first. Hidden until a finish has run.
export function AgentJobs({ taskId }: { taskId: string }) {
  const jobs = useAgentJobs(taskId).data ?? [];
  if (jobs.length === 0) return null;
  return (
    <details className={styles.history}>
      <summary>Finish history</summary>
      <ul className={styles.list}>
        {jobs.map((job) => (
          <li key={job.id} className={styles.row}>
            <span className={styles.kind}>{job.kind}</span>
            <span className={`${styles.state} ${job.state === "failed" ? styles.failed : ""}`}>
              {job.state}
            </span>
            <time dateTime={job.created_at}>{when(job)}</time>
            {mergedText(job) !== "" && <span>{mergedText(job)}</span>}
            {job.error !== "" && <span className={styles.error}>{job.error}</span>}
          </li>
        ))}
      </ul>
    </details>
  );
}
