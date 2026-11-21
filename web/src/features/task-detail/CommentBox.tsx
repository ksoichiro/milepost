import { useAddComment, useUploadTaskImage } from "../../api/mutations";
import { useDraft } from "../../lib/drafts";
import { useOnline } from "../../lib/online";
import { useQueueEntries } from "../../offline/queue";
import { MarkdownEditor } from "../markdown-editor/MarkdownEditor";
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

  return (
    <div className={styles.box} onDragOver={attach.onDragOver} onDrop={attach.onDrop}>
      <MarkdownEditor
        label="Comment"
        shortcut="comment"
        placeholder="Write a comment (Markdown). Cmd/Ctrl+Enter to post"
        value={text}
        onChange={setText}
        onSubmit={() => void submit()}
        onFiles={attach.addFiles}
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
