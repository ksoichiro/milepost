import { Link } from "@tanstack/react-router";
import { X } from "lucide-react";
import { useRemoveBranch } from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
import { baseOf } from "../../lib/branchBase";
import { MergeReviewLink } from "../branches/MergeReviewLink";
import styles from "./Section.module.css";
import branchStyles from "./Branches.module.css";

const stageLabels: Record<string, string> = {
  branch: "Branch",
  merged: "Merged",
  pushed: "Pushed",
};

function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

export function Branches({ task }: { task: TaskDetail }) {
  const remove = useRemoveBranch();
  const branches = task.branches ?? [];
  if (branches.length === 0) return null;

  return (
    <section className={styles.section} aria-label="Branches">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Branches</h3>
      </div>
      <ul className={styles.list}>
        {branches.map((item) => {
          const base = baseOf(item);
          return (
            <li key={item.id} className={styles.row}>
              <Link
                to="/p/$prefix/branches"
                params={{ prefix: task.prefix }}
                search={{ branch: item.branch }}
                className={branchStyles.name}
                title="Show in the branch overview"
              >
                {item.branch}
              </Link>
              <span className={`${styles.id} ${branchStyles.sha}`}>{shortSha(item.head_sha)}</span>
              <span className={branchStyles.spacer} />
              {item.merge.known ? (
                <>
                  {item.merge.stage !== "branch" && item.merge.merge_commit && (
                    <span className={`${styles.id} ${branchStyles.sha}`}>
                      {shortSha(item.merge.merge_commit)}
                    </span>
                  )}
                  <span className={branchStyles.badge} data-stage={item.merge.stage}>
                    {stageLabels[item.merge.stage] ?? item.merge.stage}
                  </span>
                  <MergeReviewLink prefix={task.prefix} merge={item.merge} />
                </>
              ) : (
                <span className={branchStyles.hint} title={item.merge.error}>
                  {item.merge.error || "Merge state unknown"}
                </span>
              )}
              {base !== null && base.branch !== "main" && (
                <span className={branchStyles.hint} title={`Branched from ${base.branch}`}>
                  from {base.branch}
                  {(base.task_ids ?? []).map((id) => (
                    <span key={id}>
                      {" "}
                      <Link
                        to="/p/$prefix/tasks/$id"
                        params={{ prefix: task.prefix, id }}
                        className={branchStyles.name}
                      >
                        {id}
                      </Link>
                    </span>
                  ))}
                </span>
              )}
              <button
                type="button"
                className={styles.icon}
                aria-label={`Remove branch ${item.branch}`}
                title={`Remove branch ${item.branch}`}
                onClick={() => {
                  if (!window.confirm(`Remove branch ${item.branch} from this task?`)) return;
                  remove.mutate({ id: task.display_id, branchId: item.id });
                }}
              >
                <X size={14} aria-hidden />
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
