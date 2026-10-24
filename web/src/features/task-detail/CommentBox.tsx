import { useState, type KeyboardEvent } from "react";
import { useAddComment } from "../../api/mutations";
import styles from "./CommentBox.module.css";

export function CommentBox({ id }: { id: string }) {
  const [text, setText] = useState("");
  const addComment = useAddComment(id);

  async function submit() {
    const body = text.trim();
    if (body === "" || addComment.isPending) return;
    try {
      await addComment.mutateAsync(body);
      setText("");
    } catch {
      // Already reported; the text stays so it can be sent again.
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      void submit();
    }
  }

  return (
    <div className={styles.box}>
      <textarea
        className={styles.textarea}
        aria-label="Comment"
        placeholder="Write a comment (Markdown). Cmd/Ctrl+Enter to post"
        rows={3}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
      />
      <button
        type="button"
        className={styles.button}
        disabled={text.trim() === "" || addComment.isPending}
        onClick={() => void submit()}
      >
        Post comment
      </button>
    </div>
  );
}
