import {
  useEffect,
  useId,
  useRef,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import { currentMode, subscribeMode } from "./colorScheme";
import { buildSrcdoc, heightMessage, themeVariables } from "./htmlFrame";
import styles from "./Markdown.module.css";

function readVariables(): Record<string, string> {
  const style = getComputedStyle(document.documentElement);
  return Object.fromEntries(
    themeVariables.map((name) => [name, style.getPropertyValue(name).trim()]),
  );
}

// A ```html fence, drawn in a sandboxed frame. sandbox="allow-scripts" without
// allow-same-origin gives the frame an opaque origin: its script cannot reach
// the page, the token or the API. `fallback` is the code block, kept under the
// frame as the source.
export function HtmlBlock({ source, fallback }: { source: string; fallback: ReactNode }) {
  const id = useId();
  const mode = useSyncExternalStore(subscribeMode, currentMode, () => "light" as const);
  const frame = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState<number>();
  // Rebuilt on a theme change; the variables are read at the same moment.
  const srcdoc = useMemo(() => buildSrcdoc(source, id, mode, readVariables()), [source, id, mode]);
  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      const data = event.data as { type?: unknown; id?: unknown; height?: unknown } | null;
      // The origin is "null" for every sandboxed frame, so only the sender
      // window says whose message this is.
      if (event.source === null || event.source !== frame.current?.contentWindow) return;
      if (data?.type !== heightMessage || data.id !== id) return;
      if (typeof data.height === "number" && Number.isFinite(data.height) && data.height >= 0) {
        setHeight(Math.ceil(data.height));
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [id]);
  return (
    <figure className={styles.htmlFrame}>
      <iframe
        ref={frame}
        title="HTML"
        sandbox="allow-scripts"
        srcDoc={srcdoc}
        style={height === undefined ? undefined : { height }}
      />
      <details>
        <summary>Source</summary>
        {fallback}
      </details>
    </figure>
  );
}
