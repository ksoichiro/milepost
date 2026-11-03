import { useEffect, useState } from "react";
import styles from "./PreferencesScreen.module.css";
import { useReportUnsaved } from "./unsaved";

const savedMs = 3000;

type Props = {
  // The draft differs from what the server stores.
  dirty: boolean;
  // Changes whenever the draft does, so "Saved" ends at the next edit.
  draftKey: string;
  // The part of the mutation result the button reads.
  update: { isPending: boolean; isSuccess: boolean; submittedAt: number };
  ariaLabel?: string;
  disabled?: boolean;
  // The label while saving: the model fields probe the model, which takes a while.
  pendingLabel?: string;
};

// The Save button of a Server form with its state beside it: "Unsaved changes"
// while the draft differs, "Saved" for a moment after a successful save. These
// forms do not autosave, and without this nothing told the owner a change had
// not been stored.
export function SaveButton({
  dirty,
  draftKey,
  update,
  ariaLabel,
  disabled = false,
  pendingLabel = "Saving…",
}: Props) {
  // The draft as submitted, taken on the first render of the save. Adjusted
  // during render, as the forms do for the stored value. Taking it when the
  // save succeeds instead would count an edit made while it ran as saved.
  const [submitted, setSubmitted] = useState<{ at: number; draft: string } | null>(null);
  const [expiredAt, setExpiredAt] = useState<number | null>(null);
  // A save fast enough to skip the pending render is taken at success instead.
  if ((update.isPending || update.isSuccess) && update.submittedAt !== submitted?.at) {
    setSubmitted({ at: update.submittedAt, draft: draftKey });
  }
  // An edit after the submit ends this save's "Saved" for good, so reverting
  // it, or the form re-syncing over it, never shows "Saved" without a new save.
  // A re-sync alone leaves the draft clean, which tells the two apart.
  if (submitted !== null && dirty && draftKey !== submitted.draft && expiredAt !== submitted.at) {
    setExpiredAt(submitted.at);
  }
  // A clean draft after success counts too: the form re-syncs to the value the
  // server stored, which may differ from what was typed (trimmed).
  const justSaved =
    update.isSuccess &&
    submitted?.at === update.submittedAt &&
    (submitted.draft === draftKey || !dirty) &&
    submitted.at !== expiredAt;

  useEffect(() => {
    if (!justSaved || submitted === null) return;
    const at = submitted.at;
    const timer = setTimeout(() => setExpiredAt(at), savedMs);
    return () => clearTimeout(timer);
  }, [justSaved, submitted]);

  const pending = update.isPending;
  const unsaved = dirty && !pending && !justSaved;
  useReportUnsaved(dirty && !justSaved);

  let status = "";
  let state = "idle";
  if (unsaved) {
    status = "Unsaved changes";
    state = "unsaved";
  } else if (justSaved) {
    status = "Saved";
    state = "saved";
  }

  return (
    <div className={styles.saveRow}>
      <button
        type="submit"
        className={styles.saveButton}
        aria-label={ariaLabel}
        disabled={disabled || pending}
      >
        {pending ? pendingLabel : "Save"}
      </button>
      <span className={styles.saveStatus} data-state={state} aria-live="polite">
        {status}
      </span>
    </div>
  );
}
