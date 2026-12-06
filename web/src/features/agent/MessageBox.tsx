import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { useRunAgentShell, useSendAgentMessage, useUploadAgentImage } from "../../api/mutations";
import { useDraft } from "../../lib/drafts";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./MessageBox.module.css";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Play, Send } from "lucide-react";
import { AttachButton, AttachmentErrors, AttachmentList } from "./Attachments";
import { MicButton, SpeechError } from "./MicButton";
import { useSpeechInput } from "./useSpeechInput";
import { useNotifySent } from "./sentSignal";
import { useImageAttachments } from "./useImageAttachments";
import { matchSlash } from "./slashCommands";

type Props = {
  sessionId: string;
  finished: boolean;
  // Why agent sessions are unavailable on the server; the box is replaced by
  // it, since a message may need to start claude (spec 4.8).
  unavailable?: string;
  // Names offered after a leading "/" (claude's commands and skills).
  commands?: string[];
  // A chat (project chat or Ask) limits the agent's own tools, but a command
  // typed here runs with the owner's access, so the label says so.
  chat?: boolean;
};

// The longest command the server takes (4000 bytes; characters are never more).
const maxShellLength = 4000;

export function MessageBox({
  sessionId,
  finished,
  unavailable,
  commands = [],
  chat = false,
}: Props) {
  const [text, setText] = useDraft("message", sessionId);
  const send = useSendAgentMessage(sessionId);
  const runShell = useRunAgentShell(sessionId);
  const upload = useUploadAgentImage(sessionId);
  const attached = useImageAttachments((file) => upload.mutateAsync(file));
  const speech = useSpeechInput(text, setText);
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

  // A leading "!" makes the text a shell command for the worktree. Images
  // belong to messages, so one attached blocks it.
  const shellMode = text.startsWith("!");
  const shellText = shellMode ? text.slice(1).trim() : "";
  const pending = send.isPending || runShell.isPending;
  const canSend = shellMode
    ? shellText !== "" &&
      shellText.length <= maxShellLength &&
      attached.attachments.length === 0 &&
      !pending
    : (text.trim() !== "" || attached.imageIds.length > 0) &&
      !attached.uploading &&
      !attached.failed &&
      !pending;

  // Slash completion: the list is closed by Escape until the text changes.
  const [closedFor, setClosedFor] = useState<string | null>(null);
  const [active, setActive] = useState(0);
  const matches = matchSlash(text, commands);
  const listOpen = matches.length > 0 && closedFor !== text;
  const activeIndex = Math.min(active, Math.max(matches.length - 1, 0));
  function pick(name: string) {
    setText(`/${name} `);
    setActive(0);
    ref.current?.focus();
  }

  async function submit() {
    if (!canSend || !isOnline()) return;
    // Files added while the send is pending are not part of the message.
    const sent = new Set(attached.attachments.map((item) => item.id));
    const sentText = text;
    try {
      if (shellMode) await runShell.mutateAsync(shellText);
      else await send.mutateAsync({ text: sentText.trim(), imageIds: attached.imageIds });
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
    } else if (listOpen && event.key === "ArrowDown") {
      event.preventDefault();
      setActive((activeIndex + 1) % matches.length);
    } else if (listOpen && event.key === "ArrowUp") {
      event.preventDefault();
      setActive((activeIndex - 1 + matches.length) % matches.length);
    } else if (listOpen && !event.shiftKey && (event.key === "Enter" || event.key === "Tab")) {
      event.preventDefault();
      pick(matches[activeIndex]!);
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      // The first Escape closes the list, the next one leaves the field.
      if (listOpen) setClosedFor(text);
      else event.currentTarget.blur();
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
      {listOpen && (
        <ul className={styles.slashList} role="listbox" aria-label="Commands and skills">
          {matches.map((name, i) => (
            <li
              key={name}
              id={`slash-${sessionId}-${i}`}
              role="option"
              aria-selected={i === activeIndex}
              className={styles.slashItem}
              // The textarea keeps focus, so the click only picks.
              onMouseDown={(event) => {
                event.preventDefault();
                pick(name);
              }}
            >
              /{name}
            </li>
          ))}
        </ul>
      )}
      {shellMode && (
        <p className={styles.shellLabel}>
          {chat
            ? "Shell command. The agent in this chat is read-only, but this runs with your full access"
            : "Shell command in the worktree"}
        </p>
      )}
      <textarea
        ref={ref}
        className={styles.textarea}
        data-mode={shellMode ? "shell" : undefined}
        aria-label="Message to the agent"
        aria-activedescendant={listOpen ? `slash-${sessionId}-${activeIndex}` : undefined}
        placeholder="Message the agent. Cmd/Ctrl+Enter to send. / for commands, ! for a shell command"
        rows={2}
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
        onPaste={attached.onPaste}
      />
      <AttachmentErrors attached={attached} />
      <SpeechError speech={speech} />
      {shellMode && attached.attachments.length > 0 && (
        <p className={styles.error} role="alert">
          Remove the images to run a shell command.
        </p>
      )}
      {shellMode && shellText.length > maxShellLength && (
        <p className={styles.error} role="alert">
          The command is too long.
        </p>
      )}
      {pending && (
        // A loaded machine makes the agent's host slow to take a command; the
        // server keeps the request open meanwhile instead of failing it.
        <p className={styles.waiting} role="status">
          Waiting for the agent…
        </p>
      )}
      {send.isError && (
        <p className={styles.error} role="alert">
          {send.error.message}
        </p>
      )}
      {runShell.isError && (
        <p className={styles.error} role="alert">
          {runShell.error.message}
        </p>
      )}
      <div className={styles.actions}>
        <div className={styles.leading}>
          <AttachButton attached={attached} className={styles.button} />
          <MicButton speech={speech} className={styles.button} />
        </div>
        <button
          type="button"
          className={styles.button}
          disabled={!canSend || !online}
          title={online ? undefined : "offline"}
          onClick={() => void submit()}
        >
          <ButtonIcon icon={finished ? Play : Send} />
          {shellMode ? "Run" : finished ? "Continue" : "Send"}
        </button>
      </div>
    </div>
  );
}
