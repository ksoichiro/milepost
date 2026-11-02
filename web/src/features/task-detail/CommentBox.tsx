import type { KeyboardEvent } from "react";
import { useAddComment } from "../../api/mutations";
import { useDraft } from "../../lib/drafts";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./CommentBox.module.css";

export function CommentBox({ id }: { id: string }) {
  const [text, setText, clearText] = useDraft("comment", id);
  const addComment = useAddComment(id);
  const online = useOnline();

  async function submit() {
    const body = text.trim();
    if (body === "" || addComment.isPending || !isOnline()) return;
    try {
      await addComment.mutateAsync(body);
      clearText();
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
    <div className={styles.box}>
      <textarea
        className={styles.textarea}
        aria-label="Comment"
        data-shortcut="comment"
        placeholder="Write a comment (Markdown). Cmd/Ctrl+Enter to post"
        rows={3}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
      />
      <button
        type="button"
        className={styles.button}
        disabled={text.trim() === "" || addComment.isPending || !online}
        title={online ? undefined : "offline"}
        onClick={() => void submit()}
      >
        Post comment
      </button>
    </div>
  );
}
