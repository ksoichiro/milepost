import { useEffect, useRef, useState } from "react";
import { useRewindAgentSession } from "../../api/mutations";
import styles from "./OwnerEdit.module.css";
import { useNotifySent } from "./sentSignal";

// Edit of the owner's last message: the conversation goes back to before it
// and the new text is sent in its place. The discarded replies disappear from
// the timeline, so the form says so.
// A chat cannot write files, so it has no file restore. `stale` is a message
// that can no longer be redone because the conversation moved on (another
// client sent): the form stays so the draft can still be copied out.
export function OwnerEdit({
  sessionId,
  text,
  chat = false,
  stale = false,
  onEditingChange,
}: {
  sessionId: string;
  text: string;
  chat?: boolean;
  stale?: boolean;
  onEditingChange?: (editing: boolean) => void;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(text);
  const [restoreFiles, setRestoreFiles] = useState(false);
  const rewind = useRewindAgentSession(sessionId);
  const notifySent = useNotifySent();

  // Tells the timeline to keep this form mounted while it is open. The
  // callback goes through a ref so a new one each render does not close and
  // reopen the form's claim in between.
  const notify = useRef(onEditingChange);
  useEffect(() => {
    notify.current = onEditingChange;
  });
  useEffect(() => {
    if (!editing) return;
    notify.current?.(true);
    return () => notify.current?.(false);
  }, [editing]);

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
      await rewind.mutateAsync({ text: draft.trim(), restoreFiles: restoreFiles && !chat });
      setEditing(false);
      notifySent();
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
      {!chat && (
        <label className={styles.check}>
          <input
            type="checkbox"
            checked={restoreFiles}
            onChange={(event) => setRestoreFiles(event.target.checked)}
          />
          Also restore files to before this message
        </label>
      )}
      <p className={styles.note}>
        The agent&apos;s replies to this message are discarded.
        {!chat &&
          " File restore covers edits made with Claude Code's file tools, not shell commands."}
      </p>
      {stale && (
        <p className={styles.error} role="status">
          The conversation moved on, so this message can no longer be edited. Copy the draft if you
          still need it.
        </p>
      )}
      {rewind.isError && (
        <p className={styles.error} role="alert">
          {rewind.error.message}
        </p>
      )}
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          onClick={() => setEditing(false)}
          disabled={rewind.isPending}
        >
          Cancel
        </button>
        <button
          type="button"
          className={styles.button}
          onClick={() => void submit()}
          disabled={stale || rewind.isPending || draft.trim() === ""}
        >
          Resend
        </button>
      </div>
    </div>
  );
}
