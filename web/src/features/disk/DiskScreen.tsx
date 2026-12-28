import { Link } from "@tanstack/react-router";
import { GitMerge } from "lucide-react";
import { useState } from "react";
import {
  errorMessage,
  useCleanWorktree,
  useFinishTask,
  useRemoveWorktree,
} from "../../api/mutations";
import { useWorktrees } from "../../api/queries";
import type { DiskRunner, DiskWorktree, StatusCategory } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { TaskId } from "../../components/TaskId";
import { toast } from "../../components/Toast";
import { StatusDot } from "../tasks/TaskRow";
import { formatBytes } from "./bytes";
import { runnerLabel } from "../runners/runnerText";
import styles from "./DiskScreen.module.css";

// The Disk screen: every worktree of every project, largest first, with the
// two ways to free the space (design: worktree disk screen). With Remote
// Runners there is one group per machine.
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
          {worktrees.data.runners === undefined ? (
            <Machine label="Worktrees" runner={worktrees.data} rows={worktrees.data.worktrees} />
          ) : (
            worktrees.data.runners.map((runner) => (
              <section
                key={runner.id}
                className={styles.machine}
                aria-label={runnerLabel(runner.name)}
              >
                <h2 className={styles.machineName}>{runnerLabel(runner.name)}</h2>
                {runner.error !== "" ? (
                  <p className={styles.empty}>Not shown: {runner.error}</p>
                ) : (
                  <Machine
                    label={`Worktrees on ${runnerLabel(runner.name)}`}
                    runner={runner}
                    rows={worktrees.data.worktrees.filter((row) => row.runner_id === runner.id)}
                  />
                )}
              </section>
            ))
          )}
        </>
      )}
    </section>
  );
}

// The free space and the worktrees of one machine.
function Machine({
  label,
  runner,
  rows,
}: {
  label: string;
  runner: Pick<DiskRunner, "free_bytes" | "total_bytes">;
  rows: DiskWorktree[];
}) {
  return (
    <>
      <p className={styles.free} data-testid="disk-free">
        Free: {formatBytes(runner.free_bytes)} of {formatBytes(runner.total_bytes)}
      </p>
      {rows.length === 0 ? (
        <p className={styles.empty}>No worktrees.</p>
      ) : (
        <ul className={styles.list} aria-label={label}>
          {rows.map((row) => (
            <WorktreeRow key={row.path} row={row} />
          ))}
        </ul>
      )}
    </>
  );
}

// A session that is not finished is removed by finishing its task's sessions
// without merging, which keeps the task's status by naming it. Finish cannot
// remove a directory git does not list.
function finishes(row: DiskWorktree): boolean {
  return row.registered && row.session !== undefined && row.session.state !== "finished";
}

const BRANCH_STATES: Record<Exclude<DiskWorktree["branch_state"], "">, string> = {
  merged: "Merged",
  pr_merged: "Pull request merged",
  contained: "All commits in main",
  not_merged: "Not merged",
  unknown: "Merge state unknown",
};

function BranchState({ state }: { state: DiskWorktree["branch_state"] }) {
  if (state === "") return null;
  return (
    <span className={styles.branchState} data-state={state}>
      {(state === "merged" || state === "pr_merged") && <GitMerge size={13} aria-hidden="true" />}
      {BRANCH_STATES[state]}
    </span>
  );
}

function RowTask({ session }: { session: DiskWorktree["session"] }) {
  if (session === undefined) {
    return <div className={styles.meta}>No task: no agent session used this directory</div>;
  }
  const id = session.task_display_id;
  return (
    <div className={styles.task}>
      <Link
        to="/p/$prefix/tasks/$id"
        params={{ prefix: id.slice(0, id.lastIndexOf("-")), id }}
        className={styles.taskLink}
      >
        <TaskId id={id} /> <span className={styles.title}>{session.task_title}</span>
      </Link>
      <span className={styles.status}>
        <span className={styles.dot} aria-hidden="true">
          <StatusDot
            name={session.task_status}
            category={session.task_status_category as StatusCategory}
          />
        </span>
        {session.task_status}
      </span>
      <span className={styles.session}>Session {session.state}</span>
    </div>
  );
}

function branchImpact(row: DiskWorktree): string {
  if (row.branch === "") {
    return "This worktree is on no branch: commits made here that no branch holds can be lost.";
  }
  switch (row.branch_state) {
    case "merged":
    case "pr_merged":
      // Finish deletes a branch it finds merged. The plain remove never does.
      return finishes(row)
        ? `The branch ${row.branch} is merged, so it can be deleted too.`
        : `The branch ${row.branch} stays. It is merged.`;
    case "contained":
      return `The branch ${row.branch} stays. All its commits are in main.`;
    case "not_merged":
      return `The branch ${row.branch} stays with its commits, which are not merged yet.`;
    default:
      return `The branch ${row.branch} stays with its commits. Whether they are merged is unknown.`;
  }
}

function sessionImpact(row: DiskWorktree): string {
  const session = row.session;
  if (session === undefined) return "None: no agent session uses this worktree.";
  const id = session.task_display_id;
  if (!finishes(row)) return `None: the session of ${id} is already finished.`;
  return `Every unfinished session of ${id} ends and its worktree is removed too. Nothing is merged, and the task stays ${session.task_status}.`;
}

// What pressing Confirm does, from the same facts that pick the removal route.
function RemovalImpact({ row }: { row: DiskWorktree }) {
  return (
    <dl className={styles.impact}>
      <dt>Deleted</dt>
      <dd>
        The directory, with {formatBytes(row.ignored_bytes)} of files git ignores (caches, build
        output, local settings).
      </dd>
      <dt>Branch</dt>
      <dd>{branchImpact(row)}</dd>
      <dt>Sessions</dt>
      <dd>{sessionImpact(row)}</dd>
    </dl>
  );
}

function WorktreeRow({ row }: { row: DiskWorktree }) {
  const clean = useCleanWorktree();
  const remove = useRemoveWorktree();
  const finish = useFinishTask(row.session?.task_display_id ?? "");
  const [confirming, setConfirming] = useState(false);
  const busy = clean.isPending || remove.isPending || finish.isPending;
  const session = row.session;

  function runClean() {
    clean.mutate(row, {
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
    remove.mutate(row, { onSuccess: () => toast.info("Worktree removed") });
  }

  return (
    <li className={styles.row}>
      <div className={styles.top}>
        <span className={styles.path}>{row.path}</span>
        <span className={styles.size}>{formatBytes(row.size_bytes)}</span>
      </div>
      <RowTask session={session} />
      <div className={styles.meta}>
        {row.registered ? (
          <span>Ignored files: {formatBytes(row.ignored_bytes)}</span>
        ) : (
          <span>Not registered with git</span>
        )}
        {row.project_prefix !== "" && <span>{row.project_prefix}</span>}
        {row.branch !== "" && <span>{row.branch}</span>}
        <BranchState state={row.branch_state} />
        {row.dirty && <span className={styles.warn}>Uncommitted changes</span>}
        {!row.registered && row.can_remove && <span>Only this empty directory is deleted</span>}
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
          <div className={styles.confirm} role="group" aria-label={`Remove ${row.path}`}>
            <div>Remove {row.path}?</div>
            <RemovalImpact row={row} />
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
          </div>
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
