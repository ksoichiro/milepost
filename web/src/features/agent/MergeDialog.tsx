import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { DialogContent } from "../../components/DialogContent";
import { ApiError } from "../../api/client";
import { errorMessage, useMergeTask } from "../../api/mutations";
import { useFinishCandidates } from "../../api/queries";
import type { MergeMethod, MergeResult } from "../../api/types";
import { useViewport } from "../../lib/useViewport";
import { CandidateList } from "./CandidateList";
import { InstructionChangesConfirm } from "./InstructionChangesConfirm";
import { MergeMethodField } from "./MergeMethodField";
import styles from "./StartDialog.module.css";
import { useCandidateSelection } from "./useCandidateSelection";
import { ButtonIcon } from "../../components/ButtonIcon";
import { GitMerge } from "lucide-react";

type Props = { taskId: string; onClose(): void };

// Merges pull requests (or branches, with the local-merge integration) and nothing else: the sessions, their worktrees and the
// task status stay, so the owner can deploy and check before finishing.
export function MergeDialog({ taskId, onClose }: Props) {
  const phone = useViewport() === "phone";
  const candidatesQuery = useFinishCandidates(taskId, true);
  const merge = useMergeTask(taskId);
  const [result, setResult] = useState<MergeResult | null>(null);
  const [method, setMethod] = useState<"" | MergeMethod>("");
  const [failure, setFailure] = useState<string | null>(null);

  const candidates = candidatesQuery.data;
  const { cleared, selected, toggle, instructionFiles, confirmed, setConfirmed, confirmReady } =
    useCandidateSelection(candidates);
  const pending = merge.isPending;

  function run() {
    setFailure(null);
    merge.mutate(
      {
        merge: selected,
        ...(method === "" ? {} : { merge_method: method }),
        ...(instructionFiles.length > 0 ? { confirm_instruction_changes: true } : {}),
      },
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
        <DialogContent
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
              ) : candidatesQuery.isFetching || candidates === undefined ? (
                <p className={`${styles.muted} ${styles.checking}`}>
                  <span
                    className={styles.spinner}
                    aria-hidden="true"
                    data-testid="candidates-spinner"
                  />
                  Checking pull requests...
                </p>
              ) : candidates.length === 0 ? (
                <p className={styles.muted}>No open pull request on this task.</p>
              ) : (
                <CandidateList
                  candidates={candidates}
                  cleared={cleared}
                  disabled={pending}
                  onToggle={toggle}
                />
              )}
              {candidates !== undefined && candidates.length > 0 && (
                <MergeMethodField
                  taskId={taskId}
                  value={method}
                  onChange={setMethod}
                  disabled={pending}
                />
              )}
              <InstructionChangesConfirm
                files={instructionFiles}
                confirmed={confirmed}
                disabled={pending}
                onChange={setConfirmed}
              />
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
                  disabled={
                    pending ||
                    candidatesQuery.isFetching ||
                    candidatesQuery.isError ||
                    selected.length === 0 ||
                    !confirmReady
                  }
                  onClick={run}
                >
                  {pending ? (
                    <span className={styles.spinner} aria-hidden="true" />
                  ) : (
                    <ButtonIcon icon={GitMerge} />
                  )}
                  Merge
                </button>
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
