import * as Dialog from "@radix-ui/react-dialog";
import { useState, type RefObject } from "react";
import dialogStyles from "../paseo/StartPaseoDialog.module.css";
import styles from "./AgentImage.module.css";
import { useAgentImage } from "./useAgentImage";
import { useNearViewport } from "./useNearViewport";

type Props = {
  sessionId: string;
  id: string;
  // Kept with the stored reference; the server derives the type of the bytes
  // from the id, so fetching does not need it.
  mediaType: string;
  // "message": inside an owner bubble. "reply": in an assistant reply.
  size: "message" | "reply";
};

export function AgentImage({ sessionId, id, size }: Props) {
  const [ref, near] = useNearViewport();
  const { url, error } = useAgentImage(sessionId, id, near);
  return <ImageThumb boxRef={ref} url={url} error={error} size={size} />;
}

// The thumbnail and its enlarge dialog, for any source of image bytes.
export function ImageThumb({
  boxRef: ref,
  url,
  error,
  size,
}: {
  boxRef: RefObject<HTMLDivElement | null>;
  url?: string;
  error?: boolean;
  size: "message" | "reply";
}) {
  const [open, setOpen] = useState(false);

  if (error) {
    return (
      <div ref={ref} className={styles.placeholder} data-error>
        Image unavailable
      </div>
    );
  }
  if (url === undefined) {
    return (
      <div ref={ref} className={styles.placeholder}>
        Loading image…
      </div>
    );
  }
  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Trigger asChild>
        <button type="button" className={styles.thumb} data-size={size} aria-label="Open image">
          <img src={url} alt="Attached image" />
        </button>
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay className={dialogStyles.overlay} />
        <Dialog.Content className={styles.dialog} aria-describedby={undefined}>
          <div className={styles.dialogHead}>
            <Dialog.Title className={dialogStyles.title}>Image</Dialog.Title>
            <Dialog.Close className={styles.close}>Close</Dialog.Close>
          </div>
          <img className={styles.full} src={url} alt="Attached image" />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
