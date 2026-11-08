import { useEffect, useRef, useState, type RefObject } from "react";
import { useReviewRefinement, useUploadTaskImage } from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
import { useAutosave, type AutosaveStatus } from "../../lib/useAutosave";
import { AttachControls, AttachErrors, AttachmentList } from "./AttachmentList";
import { Markdown } from "./Markdown";
import { OpenQuestions } from "./OpenQuestions";
import { reviewPendingRefinement } from "./reviewPending";
import styles from "./TaskBody.module.css";
import { useFileDragGuard, useImageAttach, type ImageAttach } from "./useImageAttach";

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
  // A task with a description is mostly read, so it opens as rendered
  // Markdown. An empty one has nothing to show, so it opens in the editor.
  const [preview, setPreview] = useState(serverBody !== "");
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  const focusOnEdit = useRef(false);
  useEffect(() => {
    if (preview || !focusOnEdit.current) return;
    focusOnEdit.current = false;
    const field = fieldRef.current;
    if (!field) return;
    field.focus();
    field.setSelectionRange(field.value.length, field.value.length);
  }, [preview]);
  function startEdit() {
    focusOnEdit.current = true;
    setPreview(false);
  }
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
  useFileDragGuard();

  const images = task.images ?? [];
  const serverIds = images.map((image) => image.id);
  const serverKey = serverIds.join(",");
  // The ids the next write starts from: uploads that finish together and
  // quick removals must not overwrite each other with a stale list.
  const idsRef = useRef(serverIds);
  // Writes go out one at a time. Concurrent PATCHes can reach the server out
  // of order, and then an older list would replace a newer one.
  const queueRef = useRef<Promise<void>>(Promise.resolve());
  const inFlightRef = useRef(0);
  const [imageError, setImageError] = useState<string | null>(null);
  const serverKeyRef = useRef(serverKey);
  const skippedSyncRef = useRef(false);
  useEffect(() => {
    serverKeyRef.current = serverKey;
    // While writes are queued, idsRef holds the list they will leave behind.
    // The queue syncs it again once it is empty.
    if (inFlightRef.current > 0) {
      skippedSyncRef.current = true;
      return;
    }
    idsRef.current = serverKey === "" ? [] : serverKey.split(",");
  }, [serverKey]);

  // `undo` turns the list back when the write fails, touching only the id it
  // changed so other queued writes keep theirs.
  function saveImages(next: (ids: string[]) => string[], undo: (ids: string[]) => string[]) {
    idsRef.current = next(idsRef.current);
    setImageError(null);
    inFlightRef.current += 1;
    const run = queueRef.current.then(() => onSaveImages(idsRef.current));
    queueRef.current = run
      .catch((error: unknown) => {
        idsRef.current = undo(idsRef.current);
        setImageError(error instanceof Error ? error.message : "Could not save the images");
        throw error;
      })
      .then(
        () => undefined,
        () => undefined,
      )
      .finally(() => {
        inFlightRef.current -= 1;
        // Only a refresh that was skipped is applied: right after a write the
        // server list may still be the old one.
        if (inFlightRef.current === 0 && skippedSyncRef.current) {
          skippedSyncRef.current = false;
          const latest = serverKeyRef.current;
          idsRef.current = latest === "" ? [] : latest.split(",");
        }
      });
    return run;
  }

  const removeSaved = (id: string) =>
    saveImages(
      (ids) => ids.filter((kept) => kept !== id),
      (ids) => (ids.includes(id) ? ids : [...ids, id]),
    ).catch(() => undefined);

  const upload = useUploadTaskImage(task.display_id);
  const attach = useImageAttach({
    upload: (file) => upload.mutateAsync(file),
    taken: images.length,
    onUploaded: (imageId, itemId) => {
      saveImages(
        (ids) => [...ids, imageId],
        (ids) => ids.filter((kept) => kept !== imageId),
      ).catch(() => {
        // The image is not in the description, so its thumbnail goes too
        // instead of staying until a reload.
        attachRef.current?.remove(itemId);
      });
    },
  });
  const attachRef = useRef<ImageAttach | null>(null);
  useEffect(() => {
    attachRef.current = attach;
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
        <button
          type="button"
          className={styles.link}
          // The list's Enter key presses "Edit" through this attribute.
          data-shortcut="body-edit"
          onClick={() => (preview ? startEdit() : setPreview(true))}
        >
          {preview ? "Edit" : "Preview"}
        </button>
      </div>
      {preview ? (
        <div className={styles.preview} onDoubleClick={startEdit}>
          <Markdown>{text === "" ? "_No description._" : text}</Markdown>
        </div>
      ) : (
        <textarea
          className={styles.textarea}
          ref={fieldRef}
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
            // Escape leaves the field and shows the preview, so a second one
            // closes the detail. Autosave still runs on the unsaved text.
            event.preventDefault();
            event.stopPropagation();
            event.currentTarget.blur();
            setPreview(true);
          }}
        />
      )}
      <AttachmentList
        taskId={task.display_id}
        images={images}
        onRemoveImage={(id) => void removeSaved(id)}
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
