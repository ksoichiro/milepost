import { useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { useSendAgentMessage } from "../../api/mutations";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./MessageBox.module.css";

type Props = {
  sessionId: string;
  finished: boolean;
  // Why agent sessions are unavailable on the server; the box is replaced by
  // it, since a message may need to start claude (spec 4.8).
  unavailable?: string;
};

export function MessageBox({ sessionId, finished, unavailable }: Props) {
  const [text, setText] = useState("");
  const send = useSendAgentMessage(sessionId);
  const online = useOnline();
  const ref = useRef<HTMLTextAreaElement>(null);

  // Grows with the text up to the CSS max-height.
  useLayoutEffect(() => {
    const el = ref.current;
    if (el === null) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [text]);

  async function submit() {
    const body = text.trim();
    if (body === "" || send.isPending || !isOnline()) return;
    try {
      await send.mutateAsync(body);
      setText("");
    } catch {
      // Shown below; the text stays so it can be sent again.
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
    <div className={styles.box}>
      <textarea
        ref={ref}
        className={styles.textarea}
        aria-label="Message to the agent"
        placeholder="Message the agent. Cmd/Ctrl+Enter to send"
        rows={2}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
      />
      {send.isError && (
        <p className={styles.error} role="alert">
          {send.error.message}
        </p>
      )}
      <button
        type="button"
        className={styles.button}
        disabled={text.trim() === "" || send.isPending || !online}
        title={online ? undefined : "offline"}
        onClick={() => void submit()}
      >
        {finished ? "Continue" : "Send"}
      </button>
    </div>
  );
}
