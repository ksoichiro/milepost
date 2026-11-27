import { useState } from "react";
import { useUpdateRefineSuggestion } from "../../api/mutations";
import type { components } from "../../api/schema";
import styles from "./RefineAnalysisScreen.module.css";

type Suggestion = components["schemas"]["RefineSuggestion"];

// The API limits the text in bytes, not characters.
export const maxTextBytes = 500;
export const maxReasonBytes = 1000;

function byteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}

type Props = {
  prefix: string;
  suggestion: Suggestion;
  // The "In effect" list only offers Revoke, the analyses list the full set.
  revokeOnly?: boolean;
};

export function SuggestionItem({ prefix, suggestion, revokeOnly = false }: Props) {
  const update = useUpdateRefineSuggestion(prefix);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(suggestion.text);
  const bytes = byteLength(draft);
  const valid = draft.trim() !== "" && bytes <= maxTextBytes;
  // Reject and Revoke open a form for the optional reason first.
  const [rejecting, setRejecting] = useState(false);
  const [reason, setReason] = useState("");
  const reasonBytes = byteLength(reason);

  function reject() {
    update.mutate(
      { id: suggestion.id, patch: { status: "rejected", reject_reason: reason.trim() } },
      { onSuccess: () => setRejecting(false) },
    );
  }

  function setStatus(status: Suggestion["status"]) {
    update.mutate({ id: suggestion.id, patch: { status } });
  }

  function save() {
    update.mutate(
      { id: suggestion.id, patch: { text: draft.trim() } },
      { onSuccess: () => setEditing(false) },
    );
  }

  if (editing) {
    return (
      <li className={styles.suggestion}>
        <label className={styles.editLabel}>
          <span className={styles.visuallyHidden}>Suggestion text</span>
          <textarea
            className={styles.textarea}
            rows={3}
            value={draft}
            onChange={(changed) => setDraft(changed.target.value)}
          />
        </label>
        <div className={styles.actions}>
          <span className={bytes > maxTextBytes ? styles.over : styles.hint}>
            {bytes} / {maxTextBytes} bytes
          </span>
          <button
            type="button"
            className={styles.button}
            disabled={!valid || update.isPending}
            onClick={save}
          >
            Save
          </button>
          <button
            type="button"
            className={styles.button}
            onClick={() => {
              setEditing(false);
              setDraft(suggestion.text);
            }}
          >
            Cancel
          </button>
        </div>
      </li>
    );
  }

  if (rejecting) {
    return (
      <li className={styles.suggestion}>
        <p className={styles.text}>{suggestion.text}</p>
        <label className={styles.editLabel}>
          <span className={styles.hint}>
            Reason (optional). A condition under which it would be accepted helps the next analysis.
          </span>
          <textarea
            className={styles.textarea}
            rows={3}
            value={reason}
            onChange={(changed) => setReason(changed.target.value)}
          />
        </label>
        <div className={styles.actions}>
          <span className={reasonBytes > maxReasonBytes ? styles.over : styles.hint}>
            {reasonBytes} / {maxReasonBytes} bytes
          </span>
          <button
            type="button"
            className={styles.button}
            disabled={reasonBytes > maxReasonBytes || update.isPending}
            onClick={reject}
          >
            {revokeOnly ? "Confirm revoke" : "Confirm reject"}
          </button>
          <button type="button" className={styles.button} onClick={() => setRejecting(false)}>
            Cancel
          </button>
        </div>
      </li>
    );
  }

  return (
    <li className={styles.suggestion}>
      <p className={styles.text}>{suggestion.text}</p>
      {!revokeOnly && suggestion.rationale !== "" && (
        <p className={styles.rationale}>{suggestion.rationale}</p>
      )}
      {!revokeOnly && suggestion.status === "rejected" && suggestion.reject_reason !== "" && (
        <p className={styles.rationale}>Reason: {suggestion.reject_reason}</p>
      )}
      <div className={styles.actions}>
        {!revokeOnly && (
          <span className={styles.status} data-status={suggestion.status}>
            {suggestion.status}
          </span>
        )}
        {revokeOnly ? (
          <button
            type="button"
            className={styles.button}
            title="Remove this suggestion from the Refine prompt"
            disabled={update.isPending}
            onClick={() => {
              setReason("");
              setRejecting(true);
            }}
          >
            Revoke
          </button>
        ) : (
          <>
            {suggestion.status === "pending" && (
              <>
                <button
                  type="button"
                  className={styles.button}
                  disabled={update.isPending}
                  onClick={() => setStatus("approved")}
                >
                  Approve
                </button>
                <button
                  type="button"
                  className={styles.button}
                  disabled={update.isPending}
                  onClick={() => {
                    setReason("");
                    setRejecting(true);
                  }}
                >
                  Reject
                </button>
              </>
            )}
            {suggestion.status !== "pending" && (
              <button
                type="button"
                className={styles.button}
                title="Move this suggestion back to pending to decide again"
                disabled={update.isPending}
                onClick={() => setStatus("pending")}
              >
                Put back
              </button>
            )}
            <button
              type="button"
              className={styles.button}
              title="Edit the suggestion text before it goes into the Refine prompt"
              onClick={() => {
                setDraft(suggestion.text);
                setEditing(true);
              }}
            >
              Edit
            </button>
          </>
        )}
      </div>
    </li>
  );
}
