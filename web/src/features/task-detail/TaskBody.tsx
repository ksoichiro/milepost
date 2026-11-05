import { useEffect, useRef, useState, type RefObject } from "react";
import { useReviewRefinement, useUploadTaskImage } from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
import { useAutosave, type AutosaveStatus } from "../../lib/useAutosave";
import { AttachControls, AttachErrors, AttachmentList } from "./AttachmentList";
import { Markdown } from "./Markdown";
import { OpenQuestions } from "./OpenQuestions";
import { reviewPendingRefinement } from "./reviewPending";
import styles from "./TaskBody.module.css";
import { useImageAttach } from "./useImageAttach";

type Props = {
  task: TaskDetail;
  onSave(body: string): Promise<void>;
  // Replaces the description's images. Saved at once, not with the text:
  // an image is a deliberate act, and the text may be unchanged.
  onSaveImages(imageIds: string[]): Promise<void>;
  onAsk?(question: string): void;
  // Filled with the autosave's flush while the editor is mounted, so another
  // part of the detail can save a pending edit before it acts on the body.
  flushRef?: RefObject<(() => Promise<boolean>) | null>;
};

const statusLabels: Record<AutosaveStatus, string> = {
  idle: "",
  edited: "Unsaved changes",
  saving: "Saving…",
  saved: "Saved",
  failed: "Save failed",
};

export function TaskBody({ task, onSave, onSaveImages, onAsk, flushRef }: Props) {
  const serverBody = task.body ?? "";
  const [text, setText] = useState(serverBody);
  const [preview, setPreview] = useState(false);
  const review = useReviewRefinement(task.display_id, task.prefix);
  const { status, retry, flush } = useAutosave(text, onSave, {
    baseline: serverBody,
    showsFailure: true,
  });
  useEffect(() => {
    if (!flushRef) return;
    flushRef.current = flush;
    return () => {
      flushRef.current = null;
    };
  }, [flush, flushRef]);

  // A background refresh brings in what an agent wrote meanwhile. It replaces
  // the text only when there is no unsaved edit to lose.
  const [seen, setSeen] = useState(serverBody);
  if (serverBody !== seen) {
    setSeen(serverBody);
    if ((status === "idle" || status === "saved") && serverBody !== text) setText(serverBody);
  }

  const pending = reviewPendingRefinement(task);

  const images = task.images ?? [];
  const serverIds = images.map((image) => image.id);
  const serverKey = serverIds.join(",");
  // The ids the next write starts from: uploads that finish together and
  // quick removals must not overwrite each other with a stale list.
  const idsRef = useRef(serverIds);
  const [imageError, setImageError] = useState<string | null>(null);
  useEffect(() => {
    idsRef.current = serverKey === "" ? [] : serverKey.split(",");
  }, [serverKey]);

  function saveImages(ids: string[]) {
    idsRef.current = ids;
    setImageError(null);
    onSaveImages(ids).catch((error: unknown) => {
      idsRef.current = serverKey === "" ? [] : serverKey.split(",");
      setImageError(error instanceof Error ? error.message : "Could not save the images");
    });
  }

  const upload = useUploadTaskImage(task.display_id);
  const attach = useImageAttach({
    upload: (file) => upload.mutateAsync(file),
    taken: images.length,
    onUploaded: (imageId) => saveImages([...idsRef.current, imageId]),
  });
  // An uploaded file moves from the attach list to the saved list once the
  // server reports it, so it is not drawn twice.
  const shown = new Set(serverIds);
  const { items, remove } = attach;
  useEffect(() => {
    for (const item of items) {
      if (item.imageId !== undefined && shown.has(item.imageId)) remove(item.id);
    }
    // `shown` is derived from serverKey.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, serverKey, remove]);

  return (
    <section
      className={styles.body}
      aria-label="Description"
      onDragOver={attach.onDragOver}
      onDrop={attach.onDrop}
    >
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
          onPaste={attach.onPaste}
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
      <AttachmentList
        taskId={task.display_id}
        images={images}
        onRemoveImage={(id) => saveImages(idsRef.current.filter((kept) => kept !== id))}
        attach={attach}
        hidden={shown}
      />
      <div className={styles.attachRow}>
        <AttachControls attach={attach} label="the description" />
      </div>
      <AttachErrors attach={attach} />
      {imageError !== null && (
        <p className={styles.imageError} role="alert">
          {imageError}
        </p>
      )}
    </section>
  );
}
