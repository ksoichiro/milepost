import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { useRunAgentShell, useSendAgentMessage, useUploadAgentImage } from "../../api/mutations";
import { useAgentMessages } from "../../api/queries";
import type { AgentMessage } from "../../api/types";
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
  // Whether the messages that wait for delivery are listed above the box.
  listsWaiting?: boolean;
};

// A message whose send the server has not answered yet.
type Sending = {
  text: string;
  imageIds: string[];
  // The attachments it was sent with.
  attachments: Set<number>;
  // The messages that were listed before it.
  before: Set<string>;
  // Whether it left the box because it is listed now, and whether its text was
  // still there to take.
  listed: boolean;
  tookText: boolean;
};

function isSame(message: AgentMessage, sending: Sending): boolean {
  return (
    !sending.before.has(message.id) &&
    message.text === sending.text.trim() &&
    (message.image_ids ?? []).join() === sending.imageIds.join()
  );
}

// The longest command the server takes (4000 bytes; characters are never more).
const maxShellLength = 4000;

export function MessageBox({
  sessionId,
  finished,
  unavailable,
  commands = [],
  chat = false,
  listsWaiting = false,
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

  // Only what was sent goes. Text typed while the send was pending stays.
  function takeText(sentText: string): boolean {
    const latest = textRef.current;
    if (!latest.startsWith(sentText)) return false;
    setText(latest.slice(sentText.length).trimStart());
    return true;
  }

  // The server answers a send only when it knows what became of the message,
  // which takes up to 45 seconds when the agent's machine just went to sleep.
  // The message is stored and listed long before. It leaves the box then, or it
  // would show twice and a reload would offer it for a second send.
  const waiting = useAgentMessages(sessionId, listsWaiting).data;
  const sendingRef = useRef<Sending | null>(null);
  useEffect(() => {
    const sending = sendingRef.current;
    if (!listsWaiting || sending === null || sending.listed) return;
    if (!waiting?.some((message) => isSame(message, sending))) return;
    sending.listed = true;
    sending.tookText = takeText(sending.text);
    attached.hold(sending.attachments, true);
    notifySent();
  });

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
    const sending: Sending = {
      text,
      imageIds: attached.imageIds,
      attachments: new Set(attached.attachments.map((item) => item.id)),
      before: new Set(waiting?.map((message) => message.id)),
      listed: false,
      tookText: false,
    };
    try {
      if (shellMode) await runShell.mutateAsync(shellText);
      else {
        sendingRef.current = sending;
        await send.mutateAsync({ text: text.trim(), imageIds: sending.imageIds });
      }
      attached.discard(sending.attachments);
      if (!sending.listed) {
        takeText(sending.text);
        notifySent();
      }
    } catch {
      // Shown below; the text and images stay, or come back, so they can be
      // sent again.
      if (sending.listed) attached.hold(sending.attachments, false);
      if (sending.tookText) {
        const latest = textRef.current;
        setText(latest === "" ? sending.text : `${sending.text}\n\n${latest}`);
      }
    } finally {
      sendingRef.current = null;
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
