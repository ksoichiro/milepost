import { Copy } from "lucide-react";
import { useAgentJobs } from "../../api/queries";
import type { AgentJob } from "../../api/types";
import { copyText } from "../../lib/clipboard";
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

// The background jobs of a task (finish and start), newest first. Hidden until
// one has run.
export function AgentJobs({ taskId }: { taskId: string }) {
  const jobs = useAgentJobs(taskId).data ?? [];
  if (jobs.length === 0) return null;
  return (
    <details className={styles.history}>
      <summary>Job history</summary>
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
            {(job.kept_worktrees ?? []).length > 0 && (
              <div className={styles.kept}>
                <span>Kept worktrees</span>
                {(job.kept_worktrees ?? []).map((path) => (
                  <span key={path} className={styles.path}>
                    <code>{path}</code>
                    <button
                      type="button"
                      className={styles.copy}
                      aria-label={`Copy ${path}`}
                      onClick={() => void copyText(path)}
                    >
                      <Copy size={14} aria-hidden />
                    </button>
                  </span>
                ))}
              </div>
            )}
          </li>
        ))}
      </ul>
    </details>
  );
}
