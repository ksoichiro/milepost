import { useEffect, useLayoutEffect, useRef, type KeyboardEvent } from "react";
import { writtenText, type LineComment } from "./lineComments";
import styles from "./Comments.module.css";

// The comment below its line: the text, or the editor while it has a draft.
export function CommentBox({
  comment,
  focus,
  onChange,
  onAdd,
  onCancel,
  onEdit,
  onDelete,
}: {
  comment: LineComment;
  // A new object asks for the focus. Null for an editor the owner did not just
  // open, such as one restored after a reload.
  focus: object | null;
  onChange: (text: string) => void;
  onAdd: () => void;
  onCancel: () => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const { draft, line, side } = comment;
  const name = `${side === "old" ? "old line" : "line"} ${line}`;
  const field = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (focus === null) return;
    field.current?.focus();
    // The focus alone can leave the buttons below the edge of the screen.
    // jsdom has no scrollIntoView.
    field.current?.closest("[data-comment]")?.scrollIntoView?.({ block: "nearest" });
  }, [focus]);
  // Grows with the text up to the CSS max-height.
  useLayoutEffect(() => {
    const el = field.current;
    if (el === null) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [draft]);

  if (draft === undefined) {
    return (
      <div className={styles.comment} data-comment>
        <p className={styles.name}>Comment on {name}, not sent yet</p>
        <p className={styles.text}>{writtenText(comment)}</p>
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.button}
            aria-label={`Delete the comment on ${name}`}
            onClick={onDelete}
          >
            Delete
          </button>
          <button
            type="button"
            className={styles.button}
            aria-label={`Edit the comment on ${name}`}
            onClick={onEdit}
          >
            Edit
          </button>
        </div>
      </div>
    );
  }

  const canAdd = draft.trim() !== "";
  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    // The Enter that confirms an IME conversion must not add. Safari reports
    // keyCode 229 for it even after compositionend.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      if (canAdd) onAdd();
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      // Text someone wrote is only thrown away by the button.
      if (canAdd) event.currentTarget.blur();
      else onCancel();
    }
  }
  return (
    <div className={styles.comment} data-comment>
      <p className={styles.name}>Comment on {name}</p>
      <textarea
        ref={field}
        className={styles.textarea}
        aria-label={`Comment on ${name}`}
        placeholder="Comment for the agent. Cmd/Ctrl+Enter to add"
        rows={2}
        value={draft}
        onChange={(event) => onChange(event.target.value)}
        onKeyDown={onKeyDown}
      />
      <div className={styles.actions}>
        <button type="button" className={styles.button} onClick={onCancel}>
          Cancel
        </button>
        <button
          type="button"
          className={styles.button}
          data-primary
          disabled={!canAdd}
          onClick={onAdd}
        >
          {comment.body === "" ? "Add comment" : "Save"}
        </button>
      </div>
    </div>
  );
}
