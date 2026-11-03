import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { errorMessage, useFinishTask } from "../../api/mutations";
import { useFinishCandidates, useLookups } from "../../api/queries";
import { toast } from "../../components/Toast";
import { useViewport } from "../../lib/useViewport";
import styles from "../paseo/StartPaseoDialog.module.css";
import local from "./FinishDialog.module.css";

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
  // Every mergeable pull request starts selected (which also preselects a
  // single one); only the boxes the user cleared are remembered.
  const [cleared, setCleared] = useState<Set<string>>(new Set());
  const [failure, setFailure] = useState<string | null>(null);

  const candidates = candidatesQuery.data;
  const mergeable = (candidates ?? []).filter((c) => c.mergeable);
  const selected = mergeable.filter((c) => !cleared.has(c.url)).map((c) => c.url);
  // Waits for the statuses so the request carries the one on display. A
  // failed lookup must not block finishing.
  const pending = finish.isPending;
  const statusesLoading = lookups.isPending && lookups.error === null;

  function toggle(url: string) {
    setCleared((current) => {
      const next = new Set(current);
      if (!next.delete(url)) next.add(url);
      return next;
    });
  }

  function run(merge: string[]) {
    setFailure(null);
    finish.mutate(status === "" ? { merge } : { merge, status }, {
      // The server only accepted the job; the outcome comes as a toast
      // (useFinishJobWatch) when it ends.
      onSuccess: () => {
        toast.info(`Finishing ${taskId} in the background`);
        onClose();
      },
      onError: (error) => {
        setFailure(errorMessage(error));
      },
    });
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
                  disabled={pending || statusesLoading || stillOpen}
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
                    statusesLoading ||
                    candidates === undefined ||
                    selected.length === 0 ||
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
