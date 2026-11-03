import { useState } from "react";
import { useReviewRefinement } from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
import { useAutosave, type AutosaveStatus } from "../../lib/useAutosave";
import { Markdown } from "./Markdown";
import { OpenQuestions } from "./OpenQuestions";
import { reviewPendingRefinement } from "./reviewPending";
import styles from "./TaskBody.module.css";

type Props = {
  task: TaskDetail;
  onSave(body: string): Promise<void>;
  onAsk?(question: string): void;
};

const statusLabels: Record<AutosaveStatus, string> = {
  idle: "",
  edited: "Unsaved changes",
  saving: "Saving…",
  saved: "Saved",
  failed: "Save failed",
};

export function TaskBody({ task, onSave, onAsk }: Props) {
  const serverBody = task.body ?? "";
  const [text, setText] = useState(serverBody);
  const [preview, setPreview] = useState(false);
  const review = useReviewRefinement(task.display_id, task.prefix);
  const { status, retry } = useAutosave(text, onSave, {
    baseline: serverBody,
    showsFailure: true,
  });

  // A background refresh brings in what an agent wrote meanwhile. It replaces
  // the text only when there is no unsaved edit to lose.
  const [seen, setSeen] = useState(serverBody);
  if (serverBody !== seen) {
    setSeen(serverBody);
    if ((status === "idle" || status === "saved") && serverBody !== text) setText(serverBody);
  }

  const pending = reviewPendingRefinement(task);

  return (
    <section className={styles.body} aria-label="Description">
      <OpenQuestions
        text={text}
        onChange={setText}
        onAsk={onAsk}
        review={
          pending
            ? {
                onReview: () => review.mutate(pending.id),
                saved: status === "idle" || status === "saved",
                busy: review.isPending,
              }
            : undefined
        }
      />
      <div className={styles.bar}>
        <h3 className={styles.heading}>Description</h3>
        <span className={styles.status} data-status={status} aria-live="polite">
          {statusLabels[status]}
        </span>
        {status === "failed" && (
          <button type="button" className={styles.link} onClick={retry}>
            Retry
          </button>
        )}
        <button type="button" className={styles.link} onClick={() => setPreview((on) => !on)}>
          {preview ? "Edit" : "Preview"}
        </button>
      </div>
      {preview ? (
        <Markdown>{text === "" ? "_No description._" : text}</Markdown>
      ) : (
        <textarea
          className={styles.textarea}
          aria-label="Body"
          placeholder="Add a description (Markdown)"
          value={text}
          // Rows follow the lines; browsers with field-sizing also follow
          // wrapped lines through the stylesheet.
          rows={Math.max(4, text.split("\n").length + 1)}
          data-shortcut="body"
          onChange={(event) => setText(event.target.value)}
          onKeyDown={(event) => {
            // Escape during IME composition cancels the conversion.
            if (event.nativeEvent.isComposing || event.key !== "Escape") return;
            // Escape leaves the field, so a second one closes the detail.
            event.preventDefault();
            event.stopPropagation();
            event.currentTarget.blur();
          }}
        />
      )}
    </section>
  );
}
