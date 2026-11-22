import { History } from "lucide-react";
import { ToolbarAction } from "../../components/ToolbarAction";
import * as Popover from "@radix-ui/react-popover";
import { Copy } from "lucide-react";
import { useAgentJobs } from "../../api/queries";
import type { AgentJob } from "../../api/types";
import { copyText } from "../../lib/clipboard";
import toolbar from "./AgentToolbar.module.css";
import styles from "./AgentJobs.module.css";
import { formatDateTime } from "../../lib/dateTime";

function mergedText(job: AgentJob): string {
  const count = job.merged?.length ?? 0;
  if (count === 0) return "";
  return `merged ${count} pull request${count === 1 ? "" : "s"}`;
}

// A merge into a branch (not a pull request) is recorded as "branch:<name>"
// and has no page to link to.
function isLink(url: string): boolean {
  return /^https?:\/\//.test(url);
}

function when(job: AgentJob): string {
  return formatDateTime(new Date(job.created_at));
}

// The background jobs of a task (finish and start), newest first, in a popover
// opened from the toolbar. Hidden until one has run. It is a popover rather
// than a block below the conversation because the message dock sticks to the
// window bottom and would cover such a block.
export function AgentJobs({ taskId }: { taskId: string }) {
  const jobs = useAgentJobs(taskId).data ?? [];
  if (jobs.length === 0) return null;
  return (
    <Popover.Root>
      <ToolbarAction label={`Job history (${jobs.length})`}>
        <Popover.Trigger className={toolbar.button} aria-label={`Job history (${jobs.length})`}>
          <History size={14} aria-hidden /> <span>{jobs.length}</span>
        </Popover.Trigger>
      </ToolbarAction>
      <Popover.Portal>
        <Popover.Content className={toolbar.popover} align="start" sideOffset={4}>
          <ul className={styles.list}>
            {jobs.map((job) => (
              <li key={job.id} className={styles.row}>
                <span className={styles.kind}>{job.kind}</span>
                <span className={`${styles.state} ${job.state === "failed" ? styles.failed : ""}`}>
                  {job.state}
                </span>
                <time dateTime={job.created_at}>{when(job)}</time>
                {job.kind === "start" && job.session_id !== "" && (
                  <span>
                    session <code>{job.session_id}</code>
                  </span>
                )}
                {mergedText(job) !== "" && <span>{mergedText(job)}</span>}
                {(job.merged ?? []).length > 0 && (
                  <div className={styles.merged}>
                    {(job.merged ?? []).map((url) => (
                      <div key={url}>
                        {isLink(url) ? (
                          <a href={url} target="_blank" rel="noreferrer">
                            {url}
                          </a>
                        ) : (
                          url
                        )}
                      </div>
                    ))}
                  </div>
                )}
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
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
