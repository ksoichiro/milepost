import * as Dialog from "@radix-ui/react-dialog";
import {
  useCallback,
  useRef,
  useState,
  type RefObject,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { usePageZoomLock } from "../../lib/pageZoomLock";
import dialogStyles from "./StartDialog.module.css";
import styles from "./AgentImage.module.css";
import { useAgentImage } from "./useAgentImage";
import { useNearViewport } from "./useNearViewport";

type Props = {
  sessionId: string;
  id: string;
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
  alt = "Attached image",
}: {
  boxRef: RefObject<HTMLDivElement | null>;
  url?: string;
  error?: boolean;
  // "diagram": a Mermaid diagram in Markdown, as wide as its column.
  size: "message" | "reply" | "diagram";
  alt?: string;
}) {
  const [open, setOpen] = useState(false);
  const [view, setView] = useState({ scale: 1, x: 0, y: 0 });
  const area = useRef<HTMLDivElement>(null);
  const image = useRef<HTMLImageElement>(null);
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const lastTap = useRef(0);
  const lastTouch = useRef(0);
  const gestureMoved = useRef(false);
  const touchStart = useRef({ x: 0, y: 0 });
  usePageZoomLock(open);

  const constrain = useCallback((next: typeof view) => {
    const bounds = area.current?.getBoundingClientRect();
    const img = image.current;
    if (!bounds || !img) return next;
    const maxX = Math.max(0, (img.offsetWidth * next.scale - bounds.width) / 2);
    const maxY = Math.max(0, (img.offsetHeight * next.scale - bounds.height) / 2);
    return {
      ...next,
      x: Math.max(-maxX, Math.min(maxX, next.x)),
      y: Math.max(-maxY, Math.min(maxY, next.y)),
    };
  }, []);

  const zoom = useCallback(
    (factor: number, point?: { x: number; y: number }) => {
      setView((old) => {
        const scale = Math.max(1, Math.min(8, old.scale * factor));
        const ratio = scale / old.scale;
        return constrain({
          scale,
          x: point ? point.x - (point.x - old.x) * ratio : old.x * ratio,
          y: point ? point.y - (point.y - old.y) * ratio : old.y * ratio,
        });
      });
    },
    [constrain],
  );

  const attachArea = useCallback(
    (element: HTMLDivElement | null) => {
      area.current = element;
      if (!element) return;
      const wheel = (event: WheelEvent) => {
        event.preventDefault();
        const rect = element.getBoundingClientRect();
        zoom(Math.exp(-event.deltaY * 0.002), {
          x: event.clientX - rect.left - rect.width / 2,
          y: event.clientY - rect.top - rect.height / 2,
        });
      };
      element.addEventListener("wheel", wheel, { passive: false });
      return () => {
        element.removeEventListener("wheel", wheel);
        area.current = null;
      };
    },
    [zoom],
  );

  function pointerDown(event: ReactPointerEvent<HTMLDivElement>) {
    if (event.pointerType === "touch") {
      event.preventDefault();
      lastTouch.current = Date.now();
    }
    if (pointers.current.size === 0) {
      gestureMoved.current = false;
      touchStart.current = { x: event.clientX, y: event.clientY };
    } else {
      gestureMoved.current = true;
    }
    event.currentTarget.setPointerCapture(event.pointerId);
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY });
  }

  function pointerMove(event: ReactPointerEvent<HTMLDivElement>) {
    const previous = pointers.current.get(event.pointerId);
    if (!previous) return;
    if (Math.hypot(event.clientX - touchStart.current.x, event.clientY - touchStart.current.y) > 8)
      gestureMoved.current = true;
    const before = [...pointers.current.values()];
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY });
    const after = [...pointers.current.values()];
    if (after.length === 1) {
      setView((old) =>
        constrain({
          ...old,
          x: old.x + event.clientX - previous.x,
          y: old.y + event.clientY - previous.y,
        }),
      );
    } else if (after.length === 2) {
      const distance = (p: typeof after) => Math.hypot(p[0]!.x - p[1]!.x, p[0]!.y - p[1]!.y);
      const rect = event.currentTarget.getBoundingClientRect();
      const oldCenter = {
        x: (before[0]!.x + before[1]!.x) / 2 - rect.left - rect.width / 2,
        y: (before[0]!.y + before[1]!.y) / 2 - rect.top - rect.height / 2,
      };
      const center = {
        x: (after[0]!.x + after[1]!.x) / 2 - rect.left - rect.width / 2,
        y: (after[0]!.y + after[1]!.y) / 2 - rect.top - rect.height / 2,
      };
      const factor = distance(before) ? distance(after) / distance(before) : 1;
      setView((old) => {
        const scale = Math.max(1, Math.min(8, old.scale * factor));
        const ratio = scale / old.scale;
        return constrain({
          scale,
          x: center.x - (oldCenter.x - old.x) * ratio,
          y: center.y - (oldCenter.y - old.y) * ratio,
        });
      });
    }
  }

  function pointerUp(event: ReactPointerEvent<HTMLDivElement>) {
    pointers.current.delete(event.pointerId);
    if (event.pointerType === "touch" && pointers.current.size === 0 && !gestureMoved.current) {
      const now = Date.now();
      if (now - lastTap.current < 300) {
        setView((old) =>
          old.scale > 1 ? { scale: 1, x: 0, y: 0 } : constrain({ scale: 2, x: 0, y: 0 }),
        );
        lastTap.current = 0;
      } else lastTap.current = now;
    }
  }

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
    <Dialog.Root
      open={open}
      onOpenChange={(value) => {
        setOpen(value);
        if (!value) {
          setView({ scale: 1, x: 0, y: 0 });
          pointers.current.clear();
          lastTap.current = 0;
        }
      }}
    >
      <Dialog.Trigger asChild>
        <button type="button" className={styles.thumb} data-size={size} aria-label="Open image">
          <img src={url} alt={alt} />
        </button>
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay className={dialogStyles.overlay} />
        <Dialog.Content className={styles.dialog} aria-describedby={undefined}>
          <div className={styles.dialogHead}>
            <Dialog.Title className={dialogStyles.title}>Image</Dialog.Title>
            <div className={styles.controls}>
              <button
                className={styles.close}
                type="button"
                aria-label="Zoom out"
                onClick={() => zoom(1 / 1.5)}
              >
                −
              </button>
              <button
                className={styles.close}
                type="button"
                aria-label="Zoom in"
                onClick={() => zoom(1.5)}
              >
                +
              </button>
              <button
                className={styles.close}
                type="button"
                aria-label="Reset zoom"
                onClick={() => setView({ scale: 1, x: 0, y: 0 })}
              >
                Reset
              </button>
              <Dialog.Close className={styles.close}>Close</Dialog.Close>
            </div>
          </div>
          <div
            ref={attachArea}
            className={styles.viewport}
            onPointerDown={pointerDown}
            onPointerMove={pointerMove}
            onPointerUp={pointerUp}
            onPointerCancel={(event) => pointers.current.delete(event.pointerId)}
            onDoubleClick={() => {
              if (Date.now() - lastTouch.current < 500) return;
              setView((old) =>
                old.scale > 1 ? { scale: 1, x: 0, y: 0 } : constrain({ scale: 2, x: 0, y: 0 }),
              );
            }}
          >
            <img
              ref={image}
              className={styles.full}
              src={url}
              alt={alt}
              draggable={false}
              style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})` }}
            />
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
