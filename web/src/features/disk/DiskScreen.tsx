import { useState } from "react";
import {
  errorMessage,
  useCleanWorktree,
  useFinishTask,
  useRemoveWorktree,
} from "../../api/mutations";
import { useWorktrees } from "../../api/queries";
import type { DiskWorktree } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { toast } from "../../components/Toast";
import { formatBytes } from "./bytes";
import styles from "./DiskScreen.module.css";

// The Disk screen: every worktree of every project, largest first, with the
// two ways to free the space (design: worktree disk screen).
export function DiskScreen() {
  const worktrees = useWorktrees();
  return (
    <section className={styles.screen}>
      <h1 className={styles.heading}>Disk</h1>
      <p className={styles.hint}>
        Worktrees of every project, largest first. Clean cache deletes only the files git ignores
        (caches and build output). Remove worktree deletes the whole directory.
      </p>
      {worktrees.data === undefined ? (
        worktrees.isError ? (
          <p role="alert" className={styles.error}>
            Could not load worktrees: {errorMessage(worktrees.error)}
          </p>
        ) : (
          <Skeleton rows={4} />
        )
      ) : (
        <>
          <p className={styles.free} data-testid="disk-free">
            Free: {formatBytes(worktrees.data.free_bytes)} of{" "}
            {formatBytes(worktrees.data.total_bytes)}
          </p>
          {worktrees.data.worktrees.length === 0 ? (
            <p className={styles.empty}>No worktrees.</p>
          ) : (
            <ul className={styles.list} aria-label="Worktrees">
              {worktrees.data.worktrees.map((row) => (
                <WorktreeRow key={row.path} row={row} />
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  );
}

// A session that is not finished is removed by finishing its task's sessions
// without merging, which keeps the task's status by naming it.
function finishes(row: DiskWorktree): boolean {
  return row.session !== undefined && row.session.state !== "finished";
}

function WorktreeRow({ row }: { row: DiskWorktree }) {
  const clean = useCleanWorktree();
  const remove = useRemoveWorktree();
  const finish = useFinishTask(row.session?.task_display_id ?? "");
  const [confirming, setConfirming] = useState(false);
  const busy = clean.isPending || remove.isPending || finish.isPending;
  const session = row.session;

  function runClean() {
    clean.mutate(row.path, {
      onSuccess: (result) => toast.info(`Freed ${formatBytes(result.freed_bytes)}`),
    });
  }

  function runRemove() {
    setConfirming(false);
    if (finishes(row) && session !== undefined) {
      finish.mutate(
        { merge: [], status: session.task_status },
        {
          onSuccess: () => toast.info(`Removing the worktree of ${session.task_display_id}`),
          onError: (error) => toast.error(errorMessage(error)),
        },
      );
      return;
    }
    remove.mutate(row.path, { onSuccess: () => toast.info("Worktree removed") });
  }

  return (
    <li className={styles.row}>
      <div className={styles.top}>
        <span className={styles.path}>{row.path}</span>
        <span className={styles.size}>{formatBytes(row.size_bytes)}</span>
      </div>
      <div className={styles.meta}>
        {row.registered ? (
          <span>Ignored files: {formatBytes(row.ignored_bytes)}</span>
        ) : (
          <span>Not registered with git</span>
        )}
        {row.project_prefix !== "" && <span>{row.project_prefix}</span>}
        {row.branch !== "" && <span>{row.branch}</span>}
        {row.dirty && <span className={styles.warn}>Uncommitted changes</span>}
        {session !== undefined && (
          <span>
            {session.task_display_id} · {session.task_status} · session {session.state}
          </span>
        )}
      </div>
      {row.blocked_reason !== "" && <div className={styles.meta}>{row.blocked_reason}</div>}
      <div className={styles.actions}>
        {row.registered && (
          <button
            type="button"
            className={styles.button}
            disabled={!row.can_clean || busy}
            title={row.can_clean ? undefined : row.blocked_reason}
            onClick={runClean}
          >
            Clean cache
          </button>
        )}
        {confirming ? (
          <span className={styles.confirm}>
            Remove {row.path}?{" "}
            <button
              type="button"
              className={`${styles.button} ${styles.danger}`}
              onClick={runRemove}
            >
              Confirm remove
            </button>{" "}
            <button type="button" className={styles.button} onClick={() => setConfirming(false)}>
              Cancel
            </button>
          </span>
        ) : (
          <button
            type="button"
            className={`${styles.button} ${styles.danger}`}
            disabled={!row.can_remove || busy}
            title={row.can_remove ? undefined : row.blocked_reason}
            onClick={() => (row.registered ? setConfirming(true) : runRemove())}
          >
            Remove worktree
          </button>
        )}
      </div>
    </li>
  );
}
