import { useState, type KeyboardEvent } from "react";
import { useDeleteComment, useUpdateComment, useUploadTaskImage } from "../../api/mutations";
import type { components } from "../../api/schema";
import { isOnline, useOnline } from "../../lib/online";
import { AttachControls, AttachErrors, AttachmentList } from "./AttachmentList";
import { useFileDragGuard, useImageAttach } from "./useImageAttach";
import { Markdown } from "./Markdown";
import styles from "./CommentActions.module.css";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Check } from "lucide-react";

type Props = {
  taskId: string;
  comment: components["schemas"]["Comment"];
  // False for comments the server refuses to change (refine results) and for
  // comments written by someone else.
  editable: boolean;
};

// The editor of one comment. It is its own component so the attach state and
// the window drag listeners exist only while a comment is being edited.
function CommentEditor({
  taskId,
  comment,
  onDone,
}: {
  taskId: string;
  comment: Props["comment"];
  onDone(): void;
}) {
  const [text, setText] = useState(comment.body);
  const update = useUpdateComment(taskId);
  const online = useOnline();
  const saved = comment.images ?? [];
  // Ids of saved images the owner has not removed in the open editor.
  const [kept, setKept] = useState(saved.map((image) => image.id));
  const upload = useUploadTaskImage(taskId);
  useFileDragGuard();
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
      onDone();
      return;
    }
    try {
      await update.mutateAsync({
        commentId: comment.id,
        body,
        // Absent leaves the images as they are.
        imageIds: imagesChanged ? imageIds : undefined,
      });
      onDone();
    } catch {
      // Already reported; the editor stays open with the text.
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      void save();
    } else if (event.key === "Escape") {
      // Escape closes the editor instead of the detail.
      event.preventDefault();
      event.stopPropagation();
      onDone();
    }
  }

  return (
    <div className={styles.editor} onDragOver={attach.onDragOver} onDrop={attach.onDrop}>
      <textarea
        className={styles.textarea}
        aria-label="Edit comment"
        rows={4}
        value={text}
        autoFocus
        onChange={(event) => setText(event.target.value)}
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
        <button type="button" className={styles.button} onClick={onDone}>
          Cancel
        </button>
        <button
          type="button"
          className={styles.button}
          disabled={!canSave || !online}
          title={online ? undefined : "offline"}
          onClick={() => void save()}
        >
          <ButtonIcon icon={Check} />
          Save
        </button>
      </div>
    </div>
  );
}

// The body of one comment with Edit and Delete for its author. The server
// refuses anyone else, so the buttons only save a failed round trip.
export function CommentBody({ taskId, comment, editable }: Props) {
  const [editing, setEditing] = useState(false);
  const remove = useDeleteComment(taskId);
  const online = useOnline();

  if (editing) {
    return <CommentEditor taskId={taskId} comment={comment} onDone={() => setEditing(false)} />;
  }

  return (
    <>
      <Markdown>{comment.body}</Markdown>
      <AttachmentList taskId={taskId} images={comment.images ?? []} />
      {editable && (
        <div className={styles.buttons}>
          <button type="button" className={styles.link} onClick={() => setEditing(true)}>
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
