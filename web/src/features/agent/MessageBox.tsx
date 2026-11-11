import { useEffect, useLayoutEffect, useRef, type KeyboardEvent } from "react";
import { useSendAgentMessage, useUploadAgentImage } from "../../api/mutations";
import { useDraft } from "../../lib/drafts";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./MessageBox.module.css";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Play, Send } from "lucide-react";
import { AttachButton, AttachmentErrors, AttachmentList } from "./Attachments";
import { useNotifySent } from "./sentSignal";
import { useImageAttachments } from "./useImageAttachments";

type Props = {
  sessionId: string;
  finished: boolean;
  // Why agent sessions are unavailable on the server; the box is replaced by
  // it, since a message may need to start claude (spec 4.8).
  unavailable?: string;
};

export function MessageBox({ sessionId, finished, unavailable }: Props) {
  const [text, setText] = useDraft("message", sessionId);
  const send = useSendAgentMessage(sessionId);
  const upload = useUploadAgentImage(sessionId);
  const attached = useImageAttachments((file) => upload.mutateAsync(file));
  const online = useOnline();
  const notifySent = useNotifySent();
  const ref = useRef<HTMLTextAreaElement>(null);
  // The text as of the last render, so a send can tell what was typed meanwhile.
  const textRef = useRef(text);
  useEffect(() => {
    textRef.current = text;
  }, [text]);

  // Grows with the text up to the CSS max-height.
  useLayoutEffect(() => {
    const el = ref.current;
    if (el === null) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [text]);

  const canSend =
    (text.trim() !== "" || attached.imageIds.length > 0) &&
    !attached.uploading &&
    !attached.failed &&
    !send.isPending;

  async function submit() {
    if (!canSend || !isOnline()) return;
    // Files added while the send is pending are not part of the message.
    const sent = new Set(attached.attachments.map((item) => item.id));
    const sentText = text;
    try {
      await send.mutateAsync({ text: sentText.trim(), imageIds: attached.imageIds });
      // Only what was sent goes. Text typed while the send was pending stays.
      const latest = textRef.current;
      setText(latest.startsWith(sentText) ? latest.slice(sentText.length).trimStart() : latest);
      attached.discard(sent);
      notifySent();
    } catch {
      // Shown below; the text and images stay so they can be sent again.
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.defaultPrevented) return;
    // The Enter that confirms an IME conversion must not send. Safari reports
    // keyCode 229 for it even after compositionend.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      void submit();
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      event.currentTarget.blur();
    }
  }

  if (unavailable !== undefined) {
    return (
      <div className={styles.box}>
        <p className={styles.unavailable} role="note">
          {unavailable}
        </p>
      </div>
    );
  }

  return (
    <div className={styles.box} onDragOver={attached.onDragOver} onDrop={attached.onDrop}>
      <AttachmentList attached={attached} />
      <textarea
        ref={ref}
        className={styles.textarea}
        aria-label="Message to the agent"
        placeholder="Message the agent. Cmd/Ctrl+Enter to send"
        rows={2}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
        onPaste={attached.onPaste}
      />
      <AttachmentErrors attached={attached} />
      {send.isError && (
        <p className={styles.error} role="alert">
          {send.error.message}
        </p>
      )}
      <div className={styles.actions}>
        <AttachButton attached={attached} className={styles.button} />
        <button
          type="button"
          className={styles.button}
          disabled={!canSend || !online}
          title={online ? undefined : "offline"}
          onClick={() => void submit()}
        >
          <ButtonIcon icon={finished ? Play : Send} />
          {finished ? "Continue" : "Send"}
        </button>
      </div>
    </div>
  );
}
