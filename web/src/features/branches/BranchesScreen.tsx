import { Link } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { useProjectBranches } from "../../api/queries";
import type { BranchBase, ProjectBranch } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { baseOf } from "../../lib/branchBase";
import { relativeTime } from "../../lib/relativeTime";
import styles from "./BranchesScreen.module.css";

const stageLabels: Record<string, string> = {
  branch: "Branch",
  merged: "Merged",
  pushed: "Pushed",
};

function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

function TaskLink({ prefix, id }: { prefix: string; id: string }) {
  return (
    <Link to="/p/$prefix/tasks/$id" params={{ prefix, id }} className={styles.taskLink}>
      {id}
    </Link>
  );
}

function BaseText({ prefix, base }: { prefix: string; base: BranchBase | null }) {
  if (base === null) return null;
  const ids = base.task_ids ?? [];
  return (
    <span>
      from <span className={styles.mono}>{base.branch}</span>
      {ids.length > 0 && (
        <>
          {" ("}
          {ids.map((id, index) => (
            <span key={id}>
              {index > 0 && ", "}
              <TaskLink prefix={prefix} id={id} />
            </span>
          ))}
          {")"}
        </>
      )}
      {base.commit !== "" && <> at {shortSha(base.commit)}</>}
    </span>
  );
}

function Row({
  prefix,
  branch,
  highlighted,
}: {
  prefix: string;
  branch: ProjectBranch;
  highlighted: boolean;
}) {
  const ref = useRef<HTMLLIElement>(null);
  useEffect(() => {
    // jsdom has no scrollIntoView.
    if (highlighted) ref.current?.scrollIntoView?.({ block: "center" });
  }, [highlighted]);
  const tasks = branch.tasks ?? [];
  const base = baseOf(branch);
  const merge = branch.merge;
  return (
    <li
      ref={ref}
      className={styles.row}
      data-highlighted={highlighted ? "true" : undefined}
      aria-current={highlighted ? "true" : undefined}
      aria-label={`Branch ${branch.name}`}
    >
      <div className={styles.head}>
        <span className={styles.name}>{branch.name}</span>
        {merge.known ? (
          <span className={styles.badge} data-stage={merge.stage}>
            {stageLabels[merge.stage] ?? merge.stage}
          </span>
        ) : (
          <span className={styles.hint} title={merge.error}>
            {merge.error || "Merge state unknown"}
          </span>
        )}
        {!branch.exists && (
          <span
            className={styles.badge}
            data-stage="deleted"
            title="The git branch no longer exists"
          >
            Deleted
          </span>
        )}
        {merge.merge_commit !== "" && merge.stage !== "branch" && (
          <span className={styles.sha}>merge {shortSha(merge.merge_commit)}</span>
        )}
        <span className={styles.spacer} />
        {branch.committed_at !== null && (
          <time
            className={styles.hint}
            dateTime={branch.committed_at}
            title={new Date(branch.committed_at).toLocaleString()}
          >
            {relativeTime(branch.committed_at)}
          </time>
        )}
      </div>
      <div className={styles.meta}>
        {branch.tip !== "" && <span className={styles.sha}>{shortSha(branch.tip)}</span>}
        {branch.subject !== "" && <span className={styles.subject}>{branch.subject}</span>}
      </div>
      <div className={styles.meta}>
        {tasks.length === 0 ? (
          <span className={styles.hint}>No task</span>
        ) : (
          tasks.map((task) => (
            <span key={task.record_id}>
              <TaskLink prefix={prefix} id={task.display_id} /> {task.title}
            </span>
          ))
        )}
      </div>
      {(base !== null || branch.worktree !== "") && (
        <div className={styles.meta}>
          <BaseText prefix={prefix} base={base} />
          {branch.worktree !== "" && (
            <span>
              worktree <span className={styles.mono}>{branch.worktree}</span>
            </span>
          )}
        </div>
      )}
    </li>
  );
}

export function BranchesScreen({ prefix, highlight }: { prefix: string; highlight?: string }) {
  const query = useProjectBranches(prefix);

  if (query.data === undefined) {
    return (
      <section className={styles.screen}>
        <h1 className={styles.heading}>Branches</h1>
        {query.isPending ? <Skeleton rows={4} /> : <p role="alert">Could not load branches.</p>}
      </section>
    );
  }

  const { branches, error, truncated, repo_path: repoPath } = query.data;
  const rows = branches ?? [];
  return (
    <section className={styles.screen}>
      <h1 className={styles.heading}>Branches</h1>
      <p className={styles.hint}>
        {repoPath !== "" ? <span className={styles.mono}>{repoPath}</span> : "No repo path"}
        {
          " · Local branches, newest first. Squash, rebase and fast-forward merges are not detected and stay at Branch."
        }
      </p>
      {error !== undefined && error !== "" && (
        <p role="status" className={styles.error}>
          {error}
        </p>
      )}
      {truncated && (
        <p role="status" className={styles.hint}>
          Only the newest {rows.length} branches are shown.
        </p>
      )}
      {rows.length === 0 ? (
        <p className={styles.empty}>No branches.</p>
      ) : (
        <ul className={styles.list} aria-label="Branches">
          {rows.map((branch) => (
            <Row
              key={branch.name}
              prefix={prefix}
              branch={branch}
              highlighted={branch.name === highlight}
            />
          ))}
        </ul>
      )}
    </section>
  );
}
