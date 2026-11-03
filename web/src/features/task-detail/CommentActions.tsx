import { useState, type KeyboardEvent } from "react";
import { useDeleteComment, useUpdateComment } from "../../api/mutations";
import type { components } from "../../api/schema";
import { isOnline, useOnline } from "../../lib/online";
import { Markdown } from "./Markdown";
import styles from "./CommentActions.module.css";

type Props = {
  taskId: string;
  comment: components["schemas"]["Comment"];
  // False for comments the server refuses to change (refine results) and for
  // comments written by someone else.
  editable: boolean;
};

// The body of one comment with Edit and Delete for its author. The server
// refuses anyone else, so the buttons only save a failed round trip.
export function CommentBody({ taskId, comment, editable }: Props) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(comment.body);
  const update = useUpdateComment(taskId);
  const remove = useDeleteComment(taskId);
  const online = useOnline();

  async function save() {
    const body = text.trim();
    if (body === "" || update.isPending || !isOnline()) return;
    if (body === comment.body.trim()) {
      setEditing(false);
      return;
    }
    try {
      await update.mutateAsync({ commentId: comment.id, body });
      setEditing(false);
    } catch {
      // Already reported; the editor stays open with the text.
    }
  }

  function onKeyDown(ev: KeyboardEvent<HTMLTextAreaElement>) {
    if (ev.key === "Enter" && (ev.metaKey || ev.ctrlKey)) {
      ev.preventDefault();
      void save();
    } else if (ev.key === "Escape") {
      // Escape closes the editor instead of the detail.
      ev.preventDefault();
      ev.stopPropagation();
      setEditing(false);
    }
  }

  if (editing) {
    return (
      <div className={styles.editor}>
        <textarea
          className={styles.textarea}
          aria-label="Edit comment"
          rows={4}
          value={text}
          autoFocus
          onChange={(ev) => setText(ev.target.value)}
          onKeyDown={onKeyDown}
        />
        <div className={styles.buttons}>
          <button type="button" className={styles.button} onClick={() => setEditing(false)}>
            Cancel
          </button>
          <button
            type="button"
            className={styles.button}
            disabled={text.trim() === "" || update.isPending || !online}
            title={online ? undefined : "offline"}
            onClick={() => void save()}
          >
            Save
          </button>
        </div>
      </div>
    );
  }

  return (
    <>
      <Markdown>{comment.body}</Markdown>
      {editable && (
        <div className={styles.buttons}>
          <button
            type="button"
            className={styles.link}
            onClick={() => {
              setText(comment.body);
              setEditing(true);
            }}
          >
            Edit
          </button>
          <button
            type="button"
            className={styles.link}
            disabled={remove.isPending || !online}
            title={online ? undefined : "offline"}
            onClick={() => {
              if (!window.confirm("Delete this comment?")) return;
              remove.mutate(comment.id);
            }}
          >
            Delete
          </button>
        </div>
      )}
    </>
  );
}
