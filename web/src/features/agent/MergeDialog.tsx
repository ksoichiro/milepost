import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { ApiError } from "../../api/client";
import { errorMessage, useMergeTask } from "../../api/mutations";
import { useFinishCandidates } from "../../api/queries";
import type { MergeResult } from "../../api/types";
import { useViewport } from "../../lib/useViewport";
import { candidateLabel } from "./candidateLabel";
import styles from "./StartDialog.module.css";
import local from "./FinishDialog.module.css";

type Props = { taskId: string; onClose(): void };

// Merges pull requests (or branches, with the local-merge integration) and nothing else: the sessions, their worktrees and the
// task status stay, so the owner can deploy and check before finishing.
export function MergeDialog({ taskId, onClose }: Props) {
  const phone = useViewport() === "phone";
  const candidatesQuery = useFinishCandidates(taskId, true);
  const merge = useMergeTask(taskId);
  // Every mergeable pull request starts selected; only the boxes the user
  // cleared are remembered.
  const [cleared, setCleared] = useState<Set<string>>(new Set());
  const [result, setResult] = useState<MergeResult | null>(null);
  const [failure, setFailure] = useState<string | null>(null);

  const candidates = candidatesQuery.data;
  const selected = (candidates ?? [])
    .filter((c) => c.mergeable && !cleared.has(c.url))
    .map((c) => c.url);
  const pending = merge.isPending;

  function toggle(url: string) {
    setCleared((current) => {
      const next = new Set(current);
      if (!next.delete(url)) next.add(url);
      return next;
    });
  }

  function run() {
    setFailure(null);
    merge.mutate(
      { merge: selected },
      {
        onSuccess: (done) => setResult(done),
        onError: (error) => {
          const merged = error instanceof ApiError ? (error.merged ?? []) : [];
          setFailure(
            merged.length > 0
              ? `${errorMessage(error)} Already merged: ${merged.join(", ")}`
              : errorMessage(error),
          );
        },
      },
    );
  }

  const mergedCount = result?.merged?.length ?? 0;
  const noun = (result?.merged ?? []).every((url) => url.startsWith("branch:"))
    ? "branch"
    : "pull request";

  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <Dialog.Content
          className={phone ? styles.sheet : styles.dialog}
          aria-describedby={undefined}
        >
          <Dialog.Title className={styles.title}>Merge pull requests of {taskId}</Dialog.Title>
          {result ? (
            <div className={styles.result}>
              <p role="status">
                Merged {mergedCount} {noun}
                {mergedCount === 1 ? "" : "s"}. The agent sessions are kept.
              </p>
              <div className={styles.actions}>
                <Dialog.Close className={styles.primary}>Close</Dialog.Close>
              </div>
            </div>
          ) : (
            <div className={styles.form}>
              {candidatesQuery.isError ? (
                <p role="alert" className={styles.error}>
                  {errorMessage(candidatesQuery.error)}
                </p>
              ) : candidates === undefined ? (
                <p className={styles.muted}>Checking pull requests...</p>
              ) : candidates.length === 0 ? (
                <p className={styles.muted}>No open pull request on this task.</p>
              ) : (
                <ul className={local.list}>
                  {candidates.map((pr) => (
                    <li key={pr.url} className={local.row}>
                      <label className={local.label}>
                        <input
                          type="checkbox"
                          checked={pr.mergeable && !cleared.has(pr.url)}
                          disabled={!pr.mergeable || pending}
                          onChange={() => toggle(pr.url)}
                        />
                        <span>{candidateLabel(pr)}</span>
                      </label>
                      {!pr.mergeable && pr.reason !== "" && (
                        <span className={styles.error}>{pr.reason}</span>
                      )}
                    </li>
                  ))}
                </ul>
              )}
              {failure !== null && (
                <p role="alert" className={styles.error}>
                  {failure}
                </p>
              )}
              <div className={styles.actions}>
                <Dialog.Close className={styles.secondary} type="button" disabled={pending}>
                  Cancel
                </Dialog.Close>
                <button
                  type="button"
                  className={styles.primary}
                  disabled={pending || selected.length === 0}
                  onClick={run}
                >
                  {pending && <span className={styles.spinner} aria-hidden="true" />}
                  Merge
                </button>
              </div>
            </div>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
