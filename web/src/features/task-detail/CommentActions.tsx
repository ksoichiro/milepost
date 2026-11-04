import { useState, type KeyboardEvent } from "react";
import { useDeleteComment, useUpdateComment, useUploadTaskImage } from "../../api/mutations";
import type { components } from "../../api/schema";
import { isOnline, useOnline } from "../../lib/online";
import { AttachControls, AttachErrors, AttachmentList } from "./AttachmentList";
import { useImageAttach } from "./useImageAttach";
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
  const saved = comment.images ?? [];
  // Ids of saved images the owner has not removed in the open editor.
  const [kept, setKept] = useState(saved.map((image) => image.id));
  const upload = useUploadTaskImage(taskId);
  const attach = useImageAttach({
    upload: (file) => upload.mutateAsync(file),
    taken: kept.length,
  });
  const imageIds = [...kept, ...attach.imageIds];
  const imagesChanged =
    imageIds.length !== saved.length || imageIds.some((id, i) => id !== saved[i]?.id);
  const canSave =
    (text.trim() !== "" || imageIds.length > 0) &&
    !attach.uploading &&
    !attach.failed &&
    !update.isPending;

  async function save() {
    const body = text.trim();
    if (!canSave || !isOnline()) return;
    if (body === comment.body.trim() && !imagesChanged) {
      setEditing(false);
      return;
    }
    try {
      await update.mutateAsync({
        commentId: comment.id,
        body,
        // Absent leaves the images as they are.
        imageIds: imagesChanged ? imageIds : undefined,
      });
      attach.reset();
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
      attach.reset();
      setEditing(false);
    }
  }

  if (editing) {
    return (
      <div className={styles.editor} onDragOver={attach.onDragOver} onDrop={attach.onDrop}>
        <textarea
          className={styles.textarea}
          aria-label="Edit comment"
          rows={4}
          value={text}
          autoFocus
          onChange={(ev) => setText(ev.target.value)}
          onKeyDown={onKeyDown}
          onPaste={attach.onPaste}
        />
        <AttachmentList
          taskId={taskId}
          images={saved.filter((image) => kept.includes(image.id))}
          onRemoveImage={(id) => setKept((list) => list.filter((keptId) => keptId !== id))}
          attach={attach}
        />
        <AttachErrors attach={attach} />
        <div className={styles.buttons}>
          <AttachControls attach={attach} label="the comment" />
          <button
            type="button"
            className={styles.button}
            onClick={() => {
              attach.reset();
              setEditing(false);
            }}
          >
            Cancel
          </button>
          <button
            type="button"
            className={styles.button}
            disabled={!canSave || !online}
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
      <AttachmentList taskId={taskId} images={saved} />
      {editable && (
        <div className={styles.buttons}>
          <button
            type="button"
            className={styles.link}
            onClick={() => {
              setText(comment.body);
              setKept(saved.map((image) => image.id));
              attach.reset();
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
