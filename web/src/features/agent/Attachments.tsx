import { Paperclip } from "lucide-react";
import { useRef } from "react";
import { ButtonIcon } from "../../components/ButtonIcon";
import { acceptedImageTypes } from "../../lib/downscaleImage";
import { acceptedVideoTypes } from "../../lib/videoFrames";
import styles from "./Attachments.module.css";
import type { ImageAttachments } from "./useImageAttachments";

// The thumbnails of the attached images, each with a remove button.
export function AttachmentList({ attached }: { attached: ImageAttachments }) {
  if (attached.attachments.length === 0) return null;
  return (
    <ul className={styles.attachments}>
      {attached.attachments.map((item) => (
        <li key={item.id} className={styles.attachment} data-status={item.status}>
          <img src={item.preview} alt={item.name} />
          {item.status === "uploading" && <span className={styles.badge}>Uploading…</span>}
          <button
            type="button"
            className={styles.remove}
            aria-label={`Remove ${item.name}`}
            onClick={() => attached.remove(item.id)}
          >
            ×
          </button>
        </li>
      ))}
    </ul>
  );
}

// Why a file was refused or failed to upload.
export function AttachmentErrors({ attached }: { attached: ImageAttachments }) {
  return (
    <>
      {attached.notice !== null && (
        <p className={styles.error} role="alert">
          {attached.notice}
        </p>
      )}
      {attached.attachments.map(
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

// The Attach button with the hidden file input it opens.
export function AttachButton({
  attached,
  className,
  disabled,
}: {
  attached: ImageAttachments;
  className?: string;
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
          attached.addFiles(Array.from(event.target.files ?? []));
          // The same file can be picked again after removing it.
          event.target.value = "";
        }}
      />
      <button
        type="button"
        className={className}
        aria-label="Attach images"
        title="Attach images"
        disabled={disabled}
        onClick={() => fileInput.current?.click()}
      >
        <ButtonIcon icon={Paperclip} />
        Attach
      </button>
    </>
  );
}
