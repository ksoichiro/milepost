import * as Dialog from "@radix-ui/react-dialog";
import { Copy } from "lucide-react";
import { useState } from "react";
import { ApiError } from "../../api/client";
import { errorMessage, useFinishTask } from "../../api/mutations";
import { useFinishCandidates } from "../../api/queries";
import type { FinishResult } from "../../api/types";
import { copyText } from "../../lib/clipboard";
import { useViewport } from "../../lib/useViewport";
import styles from "../paseo/StartPaseoDialog.module.css";
import local from "./FinishDialog.module.css";

type Props = { taskId: string; onClose(): void };

export function FinishDialog({ taskId, onClose }: Props) {
  const phone = useViewport() === "phone";
  const candidatesQuery = useFinishCandidates(taskId, true);
  const finish = useFinishTask(taskId);
  // Every mergeable pull request starts selected (which also preselects a
  // single one); only the boxes the user cleared are remembered.
  const [cleared, setCleared] = useState<Set<string>>(new Set());
  const [result, setResult] = useState<FinishResult | null>(null);
  const [failure, setFailure] = useState<string | null>(null);

  const candidates = candidatesQuery.data;
  const mergeable = (candidates ?? []).filter((c) => c.mergeable);
  const selected = mergeable.filter((c) => !cleared.has(c.url)).map((c) => c.url);
  const pending = finish.isPending;

  function toggle(url: string) {
    setCleared((current) => {
      const next = new Set(current);
      if (!next.delete(url)) next.add(url);
      return next;
    });
  }

  function run(merge: string[]) {
    setFailure(null);
    finish.mutate(merge, {
      onSuccess: (done) => setResult(done),
      onError: (error) => {
        const merged = error instanceof ApiError ? (error.merged ?? []) : [];
        setFailure(
          merged.length > 0
            ? `${errorMessage(error)} Already merged: ${merged.join(", ")}`
            : errorMessage(error),
        );
      },
    });
  }

  const kept = result?.kept_worktrees ?? [];
  const mergedCount = result?.merged?.length ?? 0;
  // Nothing to merge: no candidates, or none that can be merged.
  const nothingToMerge = candidates !== undefined && mergeable.length === 0;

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
          <Dialog.Title className={styles.title}>Merge and finish {taskId}</Dialog.Title>
          {result ? (
            <div className={styles.result}>
              <p role="status">
                Finished
                {mergedCount > 0
                  ? `, merged ${mergedCount} pull request${mergedCount === 1 ? "" : "s"}`
                  : ""}
                .
              </p>
              {kept.length > 0 && (
                <>
                  <p className={styles.warning}>These worktrees were kept:</p>
                  <ul className={local.list}>
                    {kept.map((path) => (
                      <li key={path} className={local.row}>
                        <code className={local.path}>{path}</code>
                        <button
                          type="button"
                          className={styles.secondary}
                          aria-label={`Copy ${path}`}
                          onClick={() => void copyText(path)}
                        >
                          <Copy size={14} aria-hidden />
                        </button>
                      </li>
                    ))}
                  </ul>
                </>
              )}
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
                        <span>
                          #{pr.number} {pr.title}
                        </span>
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
                {nothingToMerge ? (
                  <button
                    type="button"
                    className={styles.primary}
                    disabled={pending}
                    onClick={() => run([])}
                  >
                    {pending && <span className={styles.spinner} aria-hidden="true" />}
                    Finish without merging
                  </button>
                ) : (
                  <button
                    type="button"
                    className={styles.primary}
                    disabled={pending || candidates === undefined || selected.length === 0}
                    onClick={() => run(selected)}
                  >
                    {pending && <span className={styles.spinner} aria-hidden="true" />}
                    Merge and finish
                  </button>
                )}
              </div>
            </div>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
