import { useEffect, useRef, useState, type ClipboardEvent, type DragEvent } from "react";
import { acceptedImageTypes, downscaleImage } from "../../lib/downscaleImage";

export const maxImages = 5;

export type Attachment = {
  id: number;
  name: string;
  // Object URL of the file as picked, for the thumbnail only.
  preview: string;
  status: "uploading" | "done" | "error";
  imageId?: string;
  error?: string;
};

// The images attached to a message that is being written: picking, pasting and
// dropping, the downscale, the upload and the bookkeeping around them. The
// message box (a started conversation) and the first-prompt forms share it;
// they differ only in where `upload` puts the bytes.
export function useImageAttachments(upload: (file: File) => Promise<{ id: string }>) {
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [notice, setNotice] = useState<string | null>(null);
  const nextId = useRef(0);
  // The attachments as of now, not as of the last render: two drops before a
  // render must both see the first one's files when counting free slots, and
  // the unmount cleanup must see the latest previews. Only update() writes it.
  const attachmentsRef = useRef(attachments);
  // The upload as of the last render, so a late call never uses a stale one.
  const uploadRef = useRef(upload);
  useEffect(() => {
    uploadRef.current = upload;
  });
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
      const info = await uploadRef.current(ready);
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

  // Drops the attachments of a message that was sent. Ones added while the send
  // was pending are not in `sent` and stay.
  function discard(sent: Set<number>) {
    for (const item of attachmentsRef.current) {
      if (sent.has(item.id)) URL.revokeObjectURL(item.preview);
    }
    update((list) => list.filter((item) => !sent.has(item.id)));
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

  return {
    attachments,
    notice,
    addFiles,
    remove,
    discard,
    onPaste,
    onDragOver,
    onDrop,
    uploading: attachments.some((item) => item.status === "uploading"),
    // A failed file blocks sending until it is removed, so a message never goes
    // out without an image the owner meant to include.
    failed: attachments.some((item) => item.status === "error"),
    imageIds: attachments.flatMap((item) => (item.imageId === undefined ? [] : [item.imageId])),
  };
}

export type ImageAttachments = ReturnType<typeof useImageAttachments>;
