import { useRef } from "react";
import { acceptedImageTypes } from "../../lib/downscaleImage";
import { acceptedVideoTypes } from "../../lib/videoFrames";
import { ImageThumb } from "../agent/AgentImage";
import { useNearViewport } from "../agent/useNearViewport";
import styles from "./AttachmentList.module.css";
import type { ImageAttach } from "./useImageAttach";
import { useTaskImage } from "./useTaskImage";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Paperclip } from "lucide-react";

type Image = { id: string; media_type: string };

function TaskImage({ taskId, id }: { taskId: string; id: string }) {
  const [ref, near] = useNearViewport();
  const { url, error } = useTaskImage(taskId, id, near);
  return <ImageThumb boxRef={ref} url={url} error={error} size="message" />;
}

type Props = {
  taskId: string;
  // Images the server holds for this part.
  images: Image[];
  // Present while editing: shows a remove button on each saved image.
  onRemoveImage?(id: string): void;
  // Files picked in this editor that are not saved yet.
  attach?: ImageAttach;
  // Ids to leave out because the server list already shows them.
  hidden?: ReadonlySet<string>;
};

// The thumbnails of one part under its text. Click to enlarge.
export function AttachmentList({ taskId, images, onRemoveImage, attach, hidden }: Props) {
  const pending = (attach?.items ?? []).filter(
    (item) => item.imageId === undefined || !hidden?.has(item.imageId),
  );
  if (images.length === 0 && pending.length === 0) return null;
  return (
    <ul className={styles.list} aria-label="Images">
      {images.map((image) => (
        <li key={image.id} className={styles.item}>
          <TaskImage taskId={taskId} id={image.id} />
          {onRemoveImage && (
            <button
              type="button"
              className={styles.remove}
              aria-label="Remove image"
              onClick={() => onRemoveImage(image.id)}
            >
              ×
            </button>
          )}
        </li>
      ))}
      {pending.map((item) => (
        <li key={`new-${item.id}`} className={styles.item} data-status={item.status}>
          <img className={styles.preview} src={item.preview} alt={item.name} />
          {item.status === "uploading" && <span className={styles.badge}>Uploading…</span>}
          <button
            type="button"
            className={styles.remove}
            aria-label={`Remove ${item.name}`}
            onClick={() => {
              // An uploaded file may already be named by a write, as in the
              // description, so the saved list has to drop it as well.
              if (item.imageId !== undefined) onRemoveImage?.(item.imageId);
              attach?.remove(item.id);
            }}
          >
            ×
          </button>
        </li>
      ))}
    </ul>
  );
}

// The picker button, its hidden input and the errors of the attach hook.
export function AttachControls({
  attach,
  label,
  disabled = false,
}: {
  attach: ImageAttach;
  label: string;
  // Uploads need the server, so the comment box turns this on while offline.
  disabled?: boolean;
}) {
  const fileInput = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={fileInput}
        type="file"
        multiple
        hidden
        accept={[...acceptedImageTypes, ...acceptedVideoTypes].join(",")}
        onChange={(event) => {
          attach.addFiles(Array.from(event.target.files ?? []));
          // The same file can be picked again after removing it.
          event.target.value = "";
        }}
      />
      <button
        type="button"
        className={styles.attach}
        aria-label={`Attach images to ${label}`}
        title={disabled ? "offline" : "Attach images"}
        disabled={disabled}
        onClick={() => fileInput.current?.click()}
      >
        <ButtonIcon icon={Paperclip} />
        Attach
      </button>
    </>
  );
}

export function AttachErrors({ attach }: { attach: ImageAttach }) {
  return (
    <>
      {attach.notice !== null && (
        <p className={styles.error} role="alert">
          {attach.notice}
        </p>
      )}
      {attach.items.map(
        (item) =>
          item.error !== undefined && (
            <p key={item.id} className={styles.error} role="alert">
              {item.error}
            </p>
          ),
      )}
    </>
  );
}
