import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useRef, useState, type RefObject } from "react";
import dialogStyles from "../paseo/StartPaseoDialog.module.css";
import styles from "./AgentImage.module.css";
import { useAgentImage } from "./useAgentImage";

type Props = {
  sessionId: string;
  id: string;
  // Kept with the stored reference; the server derives the type of the bytes
  // from the id, so fetching does not need it.
  mediaType: string;
  // "message": inside an owner bubble. "reply": in an assistant reply.
  size: "message" | "reply";
};

// Rows far above or below the view do not fetch. Without IntersectionObserver
// (old browsers, jsdom) the image loads at once.
function useNearViewport(): [RefObject<HTMLDivElement | null>, boolean] {
  const ref = useRef<HTMLDivElement>(null);
  const [near, setNear] = useState(typeof IntersectionObserver === "undefined");
  useEffect(() => {
    const el = ref.current;
    if (near || el === null) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setNear(true);
          observer.disconnect();
        }
      },
      { rootMargin: "200px" },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [near]);
  return [ref, near];
}

export function AgentImage({ sessionId, id, size }: Props) {
  const [ref, near] = useNearViewport();
  const { url, error } = useAgentImage(sessionId, id, near);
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
