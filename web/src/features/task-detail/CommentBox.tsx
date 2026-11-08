import type { KeyboardEvent } from "react";
import { useAddComment, useUploadTaskImage } from "../../api/mutations";
import { useDraft } from "../../lib/drafts";
import { useOnline } from "../../lib/online";
import { useQueueEntries } from "../../offline/queue";
import { AttachControls, AttachErrors, AttachmentList } from "./AttachmentList";
import { useFileDragGuard, useImageAttach } from "./useImageAttach";
import styles from "./CommentBox.module.css";
import { ButtonIcon } from "../../components/ButtonIcon";
import { MessageSquarePlus } from "lucide-react";

export function CommentBox({ id }: { id: string }) {
  const [text, setText, clearText] = useDraft("comment", id);
  const addComment = useAddComment(id);
  const online = useOnline();
  const waiting = useQueueEntries().filter(
    (entry) => entry.kind === "comment" && entry.taskId.toUpperCase() === id.toUpperCase(),
  ).length;
  const upload = useUploadTaskImage(id);
  useFileDragGuard();
  const attach = useImageAttach({ upload: (file) => upload.mutateAsync(file) });
  const canPost =
    (text.trim() !== "" || attach.imageIds.length > 0) &&
    !attach.uploading &&
    !attach.failed &&
    !addComment.isPending;

  async function submit() {
    // Images were uploaded online and cannot be queued, so such a comment
    // waits for the connection; one without images is queued.
    if (!canPost || (!online && attach.imageIds.length > 0)) return;
    // Files added while the post is pending are not part of the comment.
    const sent = attach.items.map((item) => item.id);
    try {
      await addComment.mutateAsync({
        body: text.trim(),
        imageIds: attach.imageIds.length > 0 ? attach.imageIds : undefined,
      });
      clearText();
      for (const itemId of sent) attach.remove(itemId);
    } catch {
      // Already reported; the text stays so it can be sent again.
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    // A key the drag guard already handled is not handled again.
    if (event.defaultPrevented) return;
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      void submit();
    } else if (event.key === "Escape") {
      // Escape leaves the box instead of closing the detail.
      event.preventDefault();
      event.stopPropagation();
      event.currentTarget.blur();
    }
  }

  return (
    <div className={styles.box} onDragOver={attach.onDragOver} onDrop={attach.onDrop}>
      <textarea
        className={styles.textarea}
        aria-label="Comment"
        data-shortcut="comment"
        placeholder="Write a comment (Markdown). Cmd/Ctrl+Enter to post"
        rows={3}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
        onPaste={attach.onPaste}
      />
      <AttachmentList taskId={id} images={[]} attach={attach} />
      <AttachErrors attach={attach} />
      <div className={styles.actions}>
        <AttachControls attach={attach} label="the comment" disabled={!online} />
        {waiting > 0 && (
          <span className={styles.waiting} role="status">
            {waiting} {waiting === 1 ? "comment" : "comments"} waiting to send
          </span>
        )}
        <button
          type="button"
          className={styles.button}
          disabled={!canPost || (!online && attach.imageIds.length > 0)}
          title={!online && attach.imageIds.length > 0 ? "offline" : undefined}
          onClick={() => void submit()}
        >
          <ButtonIcon icon={MessageSquarePlus} />
          Post comment
        </button>
      </div>
    </div>
  );
}
