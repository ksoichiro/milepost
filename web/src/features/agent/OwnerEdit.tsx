import { useState } from "react";
import { useRewindAgentSession } from "../../api/mutations";
import styles from "./OwnerEdit.module.css";

// Edit of the owner's last message: the conversation goes back to before it
// and the new text is sent in its place. The discarded replies disappear from
// the timeline, so the form says so.
export function OwnerEdit({ sessionId, text }: { sessionId: string; text: string }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(text);
  const [restoreFiles, setRestoreFiles] = useState(false);
  const rewind = useRewindAgentSession(sessionId);

  if (!editing) {
    return (
      <button
        type="button"
        className={styles.edit}
        onClick={() => {
          setDraft(text);
          setEditing(true);
        }}
      >
        Edit
      </button>
    );
  }
  async function submit() {
    try {
      await rewind.mutateAsync({ text: draft.trim(), restoreFiles });
      setEditing(false);
    } catch {
      // Shown below; the text stays so it can be sent again.
    }
  }
  return (
    <div className={styles.form}>
      <textarea
        className={styles.input}
        aria-label="Edit message"
        rows={3}
        value={draft}
        onChange={(event) => setDraft(event.target.value)}
      />
      <label className={styles.check}>
        <input
          type="checkbox"
          checked={restoreFiles}
          onChange={(event) => setRestoreFiles(event.target.checked)}
        />
        Also restore files to before this message
      </label>
      <p className={styles.note}>
        The agent&apos;s replies to this message are discarded. File restore covers edits made with
        Claude Code&apos;s file tools, not shell commands.
      </p>
      {rewind.isError && (
        <p className={styles.error} role="alert">
          {rewind.error.message}
        </p>
      )}
      <div className={styles.actions}>
        <button type="button" onClick={() => setEditing(false)} disabled={rewind.isPending}>
          Cancel
        </button>
        <button
          type="button"
          onClick={() => void submit()}
          disabled={rewind.isPending || draft.trim() === ""}
        >
          Resend
        </button>
      </div>
    </div>
  );
}
