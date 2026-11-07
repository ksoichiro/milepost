import { useState } from "react";
import { useUpdateRefineSuggestion } from "../../api/mutations";
import type { components } from "../../api/schema";
import styles from "./RefineAnalysisScreen.module.css";

type Suggestion = components["schemas"]["RefineSuggestion"];

// The API limits the text in bytes, not characters.
export const maxTextBytes = 500;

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

  return (
    <li className={styles.suggestion}>
      <p className={styles.text}>{suggestion.text}</p>
      {!revokeOnly && suggestion.rationale !== "" && (
        <p className={styles.rationale}>{suggestion.rationale}</p>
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
            disabled={update.isPending}
            onClick={() => setStatus("rejected")}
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
                  onClick={() => setStatus("rejected")}
                >
                  Reject
                </button>
              </>
            )}
            {suggestion.status !== "pending" && (
              <button
                type="button"
                className={styles.button}
                disabled={update.isPending}
                onClick={() => setStatus("pending")}
              >
                Put back
              </button>
            )}
            <button
              type="button"
              className={styles.button}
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
