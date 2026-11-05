import { X } from "lucide-react";
import { useRemoveBranch } from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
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
        {branches.map((item) => (
          <li key={item.id} className={styles.row}>
            <span className={branchStyles.name}>{item.branch}</span>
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
              </>
            ) : (
              <span className={branchStyles.hint} title={item.merge.error}>
                {item.merge.error || "Merge state unknown"}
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
        ))}
      </ul>
    </section>
  );
}
