import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type DragEvent,
  type KeyboardEvent,
} from "react";
import { useSendAgentMessage, useUploadAgentImage } from "../../api/mutations";
import { acceptedImageTypes, downscaleImage } from "../../lib/downscaleImage";
import { useDraft } from "../../lib/drafts";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./MessageBox.module.css";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Paperclip, Play, Send } from "lucide-react";

type Props = {
  sessionId: string;
  finished: boolean;
  // Why agent sessions are unavailable on the server; the box is replaced by
  // it, since a message may need to start claude (spec 4.8).
  unavailable?: string;
};

const maxImages = 5;

type Attachment = {
  id: number;
  name: string;
  // Object URL of the file as picked, for the thumbnail only.
  preview: string;
  status: "uploading" | "done" | "error";
  imageId?: string;
  error?: string;
};

export function MessageBox({ sessionId, finished, unavailable }: Props) {
  const [text, setText] = useDraft("message", sessionId);
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [notice, setNotice] = useState<string | null>(null);
  const send = useSendAgentMessage(sessionId);
  const upload = useUploadAgentImage(sessionId);
  const online = useOnline();
  const ref = useRef<HTMLTextAreaElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const nextId = useRef(0);
  // The attachments as of now, not as of the last render: two drops before a
  // render must both see the first one's files when counting free slots, and
  // the unmount cleanup must see the latest previews. Only update() writes it.
  const attachmentsRef = useRef(attachments);
  // The text as of the last render, so a send can tell what was typed meanwhile.
  const textRef = useRef(text);
  useEffect(() => {
    textRef.current = text;
  }, [text]);
  // A notice about a refused file is temporary.
  useEffect(() => {
    if (notice === null) return;
    const timer = setTimeout(() => setNotice(null), 6000);
    return () => clearTimeout(timer);
  }, [notice]);
  useEffect(
    () => () => {
      for (const item of attachmentsRef.current) URL.revokeObjectURL(item.preview);
    },
    [],
  );

  // A screenshot dropped a few pixels outside the box would make the browser
  // open the file and lose the typed text, so file drags are claimed for the
  // whole window while the box is mounted. The box's own handlers still run.
  useEffect(() => {
    function guard(event: globalThis.DragEvent) {
      if (event.dataTransfer !== null && Array.from(event.dataTransfer.types).includes("Files")) {
        event.preventDefault();
      }
    }
    window.addEventListener("dragover", guard);
    window.addEventListener("drop", guard);
    return () => {
      window.removeEventListener("dragover", guard);
      window.removeEventListener("drop", guard);
    };
  }, []);

  // Grows with the text up to the CSS max-height.
  useLayoutEffect(() => {
    const el = ref.current;
    if (el === null) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [text]);

  function update(change: (list: Attachment[]) => Attachment[]) {
    attachmentsRef.current = change(attachmentsRef.current);
    setAttachments(attachmentsRef.current);
  }

  function patch(id: number, change: Partial<Attachment>) {
    // A removed attachment is not found, so its late result is dropped.
    update((list) => list.map((item) => (item.id === id ? { ...item, ...change } : item)));
  }

  async function attach(file: File, id: number) {
    let ready: File;
    try {
      ready = await downscaleImage(file);
    } catch (error) {
      patch(id, {
        status: "error",
        error: error instanceof Error ? error.message : `${file.name} could not be attached`,
      });
      return;
    }
    try {
      const info = await upload.mutateAsync(ready);
      patch(id, { status: "done", imageId: info.id });
    } catch (error) {
      patch(id, {
        status: "error",
        error: `${file.name}: ${error instanceof Error ? error.message : "upload failed"}`,
      });
    }
  }

  function addFiles(all: File[]) {
    if (all.length === 0) return;
    // A file that is not an image never becomes an attachment: it would sit in
    // the list as a failed thumbnail that blocks sending until removed.
    const files = all.filter((file) => acceptedImageTypes.includes(file.type));
    const refused = all.filter((file) => !acceptedImageTypes.includes(file.type));
    const room = Math.max(0, maxImages - attachmentsRef.current.length);
    const [firstRefused] = refused;
    if (firstRefused !== undefined) {
      const more = refused.length > 1 ? ` (and ${refused.length - 1} more)` : "";
      setNotice(`${firstRefused.name} is not a PNG, JPEG, GIF or WebP image${more}`);
    } else {
      setNotice(
        files.length > room ? `At most ${maxImages} images can be attached to a message` : null,
      );
    }
    const added = files.slice(0, room).map((file) => ({
      file,
      item: {
        id: nextId.current++,
        name: file.name,
        preview: URL.createObjectURL(file),
        status: "uploading" as const,
      },
    }));
    if (added.length === 0) return;
    update((list) => [...list, ...added.map(({ item }) => item)]);
    for (const { file, item } of added) void attach(file, item.id);
  }

  function remove(id: number) {
    const gone = attachmentsRef.current.find((item) => item.id === id);
    if (gone !== undefined) URL.revokeObjectURL(gone.preview);
    update((list) => list.filter((item) => item.id !== id));
    setNotice(null);
  }

  function onPaste(event: ClipboardEvent<HTMLTextAreaElement>) {
    const files = Array.from(event.clipboardData.files);
    // Plain text keeps its default paste.
    if (files.length === 0) return;
    event.preventDefault();
    addFiles(files);
  }

  function hasFiles(event: DragEvent) {
    return Array.from(event.dataTransfer.types).includes("Files");
  }

  function onDragOver(event: DragEvent) {
    if (hasFiles(event)) event.preventDefault();
  }

  function onDrop(event: DragEvent) {
    if (!hasFiles(event)) return;
    event.preventDefault();
    addFiles(Array.from(event.dataTransfer.files));
  }

  const uploading = attachments.some((item) => item.status === "uploading");
  // A failed file blocks sending until it is removed, so a message never goes
  // out without an image the owner meant to include.
  const failed = attachments.some((item) => item.status === "error");
  const imageIds = attachments.flatMap((item) =>
    item.imageId === undefined ? [] : [item.imageId],
  );
  const canSend =
    (text.trim() !== "" || imageIds.length > 0) && !uploading && !failed && !send.isPending;

  async function submit() {
    if (!canSend || !isOnline()) return;
    // Files added while the send is pending are not part of the message.
    const sent = new Set(attachments.map((item) => item.id));
    const sentPreviews = attachments.map((item) => item.preview);
    const sentText = text;
    try {
      await send.mutateAsync({ text: sentText.trim(), imageIds });
      // Only what was sent goes. Text typed while the send was pending stays.
      const latest = textRef.current;
      setText(latest.startsWith(sentText) ? latest.slice(sentText.length).trimStart() : latest);
      for (const preview of sentPreviews) URL.revokeObjectURL(preview);
      update((list) => list.filter((item) => !sent.has(item.id)));
      setNotice(null);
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
    <div className={styles.box} onDragOver={onDragOver} onDrop={onDrop}>
      {attachments.length > 0 && (
        <ul className={styles.attachments}>
          {attachments.map((item) => (
            <li key={item.id} className={styles.attachment} data-status={item.status}>
              <img src={item.preview} alt={item.name} />
              {item.status === "uploading" && <span className={styles.badge}>Uploading…</span>}
              <button
                type="button"
                className={styles.remove}
                aria-label={`Remove ${item.name}`}
                onClick={() => remove(item.id)}
              >
                ×
              </button>
            </li>
          ))}
        </ul>
      )}
      <textarea
        ref={ref}
        className={styles.textarea}
        aria-label="Message to the agent"
        placeholder="Message the agent. Cmd/Ctrl+Enter to send"
        rows={2}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
      />
      {notice !== null && (
        <p className={styles.error} role="alert">
          {notice}
        </p>
      )}
      {attachments.map(
        (item) =>
          item.error !== undefined && (
            <p key={item.id} className={styles.error} role="alert">
              {item.error}
            </p>
          ),
      )}
      {send.isError && (
        <p className={styles.error} role="alert">
          {send.error.message}
        </p>
      )}
      <div className={styles.actions}>
        <input
          ref={fileInput}
          type="file"
          multiple
          hidden
          accept={acceptedImageTypes.join(",")}
          onChange={(event) => {
            addFiles(Array.from(event.target.files ?? []));
            // The same file can be picked again after removing it.
            event.target.value = "";
          }}
        />
        <button
          type="button"
          className={styles.button}
          aria-label="Attach images"
          title="Attach images"
          onClick={() => fileInput.current?.click()}
        >
          <ButtonIcon icon={Paperclip} />
          Attach
        </button>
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
