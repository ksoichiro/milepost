import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type DragEvent,
} from "react";
import { downscaleImage } from "../../lib/downscaleImage";
import { extractVideoFrames, isVideo, videoFrameCount } from "../../lib/videoFrames";

export const maxTaskImages = 10;

export type Attachment = {
  id: number;
  name: string;
  // Object URL of the file as picked, for the thumbnail only.
  preview: string;
  status: "uploading" | "done" | "error";
  imageId?: string;
  error?: string;
};

type Options = {
  upload(file: File): Promise<{ id: string }>;
  // Images the part already holds, which count against the limit.
  taken?: number;
  // Called once a file is stored on the server and still unattached.
  onUploaded?(imageId: string, itemId: number): void;
};

// A screenshot dropped a few pixels outside the box would make the browser
// open the file and lose the typed text, so file drags are claimed for the
// whole window while an editor is mounted. The editor's handlers still run.
// Only editors call this: a hook per comment would register two window
// listeners for every comment on the page.
export function useFileDragGuard() {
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
}

// Drop, picker and paste for one image list. The files are downscaled and
// uploaded at once, and the server only keeps one that a write then names.
export function useImageAttach({ upload, taken = 0, onUploaded }: Options) {
  const [items, setItems] = useState<Attachment[]>([]);
  const [notice, setNotice] = useState<string | null>(null);
  // Videos whose frames are still being read, and the slots they have claimed.
  // A claimed slot counts as taken so a second drop cannot overfill the part.
  const [reading, setReading] = useState(0);
  const claimed = useRef(0);
  const nextId = useRef(0);
  const uploadRef = useRef(upload);
  const uploadedRef = useRef(onUploaded);
  const itemsRef = useRef(items);
  useEffect(() => {
    uploadRef.current = upload;
    uploadedRef.current = onUploaded;
    itemsRef.current = items;
  });
  // The unmount cleanup must see the latest previews.
  useEffect(
    () => () => {
      for (const item of itemsRef.current) URL.revokeObjectURL(item.preview);
    },
    [],
  );

  const patch = useCallback((id: number, change: Partial<Attachment>) => {
    // A removed item is not found, so its late result is dropped.
    setItems((list) => list.map((item) => (item.id === id ? { ...item, ...change } : item)));
  }, []);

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
      uploadedRef.current?.(info.id, id);
    } catch (error) {
      patch(id, {
        status: "error",
        error: `${file.name}: ${error instanceof Error ? error.message : "upload failed"}`,
      });
    }
  }

  // Starts the upload of files that are already known to be images.
  function startUploads(files: File[]) {
    const added = files.map((file) => ({
      file,
      item: {
        id: nextId.current++,
        name: file.name,
        preview: URL.createObjectURL(file),
        status: "uploading" as const,
      },
    }));
    if (added.length === 0) return;
    setItems((list) => [...list, ...added.map(({ item }) => item)]);
    for (const { file, item } of added) void attach(file, item.id);
  }

  // A video is attached as still frames, because the agents cannot read video.
  async function attachVideo(file: File, count: number) {
    setReading((n) => n + 1);
    try {
      const frames = await extractVideoFrames(file, count);
      // The slots move from claimed to attached in one step.
      claimed.current -= count;
      startUploads(frames);
    } catch (error) {
      claimed.current -= count;
      setNotice(error instanceof Error ? error.message : `${file.name} could not be attached`);
    } finally {
      setReading((n) => n - 1);
    }
  }

  function addFiles(all: File[]) {
    if (all.length === 0) return;
    const images = all.filter((file) => !isVideo(file));
    const videos = all.filter(isVideo);
    const room = Math.max(0, maxTaskImages - taken - itemsRef.current.length - claimed.current);
    const taking = images.slice(0, room);
    let left = room - taking.length;
    const frameCounts = videos.map((video) => {
      const count = Math.min(videoFrameCount, left);
      left -= count;
      return { video, count };
    });
    const overflow =
      images.length > taking.length || frameCounts.some(({ count }) => count < videoFrameCount);
    setNotice(overflow ? `At most ${maxTaskImages} images can be attached` : null);
    startUploads(taking);
    for (const { video, count } of frameCounts) {
      if (count === 0) continue;
      claimed.current += count;
      void attachVideo(video, count);
    }
  }

  const remove = useCallback((id: number) => {
    const gone = itemsRef.current.find((item) => item.id === id);
    if (gone !== undefined) URL.revokeObjectURL(gone.preview);
    setItems((list) => list.filter((item) => item.id !== id));
    setNotice(null);
  }, []);

  // Forgets every item, for after the write that named them succeeded.
  const reset = useCallback(() => {
    for (const item of itemsRef.current) URL.revokeObjectURL(item.preview);
    setItems([]);
    setNotice(null);
  }, []);

  function onPaste(event: ClipboardEvent<HTMLElement>) {
    const files = Array.from(event.clipboardData.files);
    // Plain text keeps its default paste.
    if (files.length === 0) return;
    event.preventDefault();
    addFiles(files);
  }

  const hasFiles = (event: DragEvent) => Array.from(event.dataTransfer.types).includes("Files");

  function onDragOver(event: DragEvent) {
    if (hasFiles(event)) event.preventDefault();
  }

  function onDrop(event: DragEvent) {
    if (!hasFiles(event)) return;
    event.preventDefault();
    addFiles(Array.from(event.dataTransfer.files));
  }

  return {
    items,
    notice,
    addFiles,
    remove,
    reset,
    onPaste,
    onDragOver,
    onDrop,
    uploading: reading > 0 || items.some((item) => item.status === "uploading"),
    // A failed file blocks saving until it is removed, so a write never goes
    // out without an image the owner meant to include.
    failed: items.some((item) => item.status === "error"),
    imageIds: items.flatMap((item) => (item.imageId === undefined ? [] : [item.imageId])),
  };
}

export type ImageAttach = ReturnType<typeof useImageAttach>;
