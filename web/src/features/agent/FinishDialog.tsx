import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { errorMessage, useFinishTask } from "../../api/mutations";
import { useFinishCandidates, useLookups } from "../../api/queries";
import type { MergeMethod } from "../../api/types";
import { toast } from "../../components/Toast";
import { useViewport } from "../../lib/useViewport";
import { CandidateList } from "./CandidateList";
import { InstructionChangesConfirm } from "./InstructionChangesConfirm";
import { MergeMethodField } from "./MergeMethodField";
import styles from "./StartDialog.module.css";
import { useCandidateSelection } from "./useCandidateSelection";

type Props = { taskId: string; onClose(): void };

export function FinishDialog({ taskId, onClose }: Props) {
  const phone = useViewport() === "phone";
  const candidatesQuery = useFinishCandidates(taskId, true);
  const finish = useFinishTask(taskId);
  const lookups = useLookups(taskId.split("-")[0] ?? "");
  const statuses = lookups.statuses ?? [];
  // Not remembered between dialogs: null keeps the default, the first done
  // status by rank (the list comes in rank order).
  const [chosen, setChosen] = useState<string | null>(null);
  const status = chosen ?? statuses.find((s) => s.category === "done")?.name ?? "";
  const [method, setMethod] = useState<"" | MergeMethod>("");
  const [failure, setFailure] = useState<string | null>(null);

  const candidates = candidatesQuery.data;
  const {
    cleared,
    mergeable,
    selected,
    toggle,
    instructionFiles,
    confirmed,
    setConfirmed,
    confirmReady,
  } = useCandidateSelection(candidates);
  // Waits for the statuses so the request carries the one on display. A
  // failed lookup must not block finishing.
  const pending = finish.isPending;
  const statusesLoading = lookups.isPending && lookups.error === null;

  function run(merge: string[]) {
    setFailure(null);
    finish.mutate(
      {
        merge,
        ...(status === "" ? {} : { status }),
        ...(method === "" ? {} : { merge_method: method }),
        ...(merge.length > 0 && instructionFiles.length > 0
          ? { confirm_instruction_changes: true }
          : {}),
      },
      {
        // The server only accepted the job; the outcome comes as a toast
        // (useFinishJobWatch) when it ends.
        onSuccess: () => {
          toast.info(`Finishing ${taskId} in the background`);
          onClose();
        },
        onError: (error) => {
          setFailure(errorMessage(error));
        },
      },
    );
  }

  // Nothing to merge: no candidates, or none that can be merged.
  const nothingToMerge = candidates !== undefined && mergeable.length === 0;
  // The server refuses to finish while a pull request stays open (design
  // 4.10), so the button waits instead of failing after the click. One gh
  // could not check has no state and does not count.
  const stillOpen = (candidates ?? []).some((c) => c.state === "OPEN" && !selected.includes(c.url));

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
            {!nothingToMerge && (
              <MergeMethodField
                taskId={taskId}
                value={method}
                onChange={setMethod}
                disabled={pending}
              />
            )}
            <label className={styles.field}>
              Move task to
              <select
                className={styles.control}
                value={status}
                disabled={pending || statuses.length === 0}
                onChange={(changeEvent) => setChosen(changeEvent.target.value)}
              >
                {statuses.map((s) => (
                  <option key={s.id} value={s.name}>
                    {s.name}
                  </option>
                ))}
              </select>
            </label>
            <InstructionChangesConfirm
              files={instructionFiles}
              confirmed={confirmed}
              disabled={pending}
              onChange={setConfirmed}
            />
            {stillOpen && (
              <p role="alert" className={styles.error}>
                Merge or close every open pull request before finishing.
              </p>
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
                  disabled={
                    pending ||
                    statusesLoading ||
                    stillOpen ||
                    candidatesQuery.isFetching ||
                    candidatesQuery.isError
                  }
                  onClick={() => run([])}
                >
                  {pending && <span className={styles.spinner} aria-hidden="true" />}
                  Finish without merging
                </button>
              ) : (
                <button
                  type="button"
                  className={styles.primary}
                  disabled={
                    pending ||
                    candidatesQuery.isFetching ||
                    candidatesQuery.isError ||
                    statusesLoading ||
                    candidates === undefined ||
                    selected.length === 0 ||
                    !confirmReady ||
                    stillOpen
                  }
                  onClick={() => run(selected)}
                >
                  {pending && <span className={styles.spinner} aria-hidden="true" />}
                  Merge and finish
                </button>
              )}
            </div>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
