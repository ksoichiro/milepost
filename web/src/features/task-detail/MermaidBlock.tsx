import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { ImageThumb } from "../agent/AgentImage";
import { currentMode, subscribeMode } from "./colorScheme";
import styles from "./Markdown.module.css";
import { renderMermaid, svgImageUrl, type DiagramMode } from "./mermaid";

// A ```mermaid fence. `fallback` is the code block react-markdown would have
// drawn; it shows while the library loads and stays when the source does not
// render, so a broken diagram never breaks the rest of the reply. A failure
// adds a note above it, so it does not pass for a plain code block.
export function MermaidBlock({ source, fallback }: { source: string; fallback: ReactNode }) {
  const mode = useSyncExternalStore(subscribeMode, currentMode, () => "light" as const);
  const [done, setDone] = useState<{ source: string; mode: DiagramMode; url: string | null }>();
  useEffect(() => {
    let live = true;
    void renderMermaid(source, mode).then((svg) => {
      if (live) setDone({ source, mode, url: svg === null ? null : svgImageUrl(svg) });
    });
    return () => {
      live = false;
    };
  }, [source, mode]);
  // A diagram drawn for the other mode stays until the new one is ready, so a
  // theme switch does not flash the source.
  const box = useRef<HTMLDivElement>(null);
  const current = done?.source === source ? done : undefined;
  const url = current?.url ?? null;
  if (!url) {
    if (current === undefined) return <>{fallback}</>;
    return (
      <>
        <p className={styles.diagramFailed}>Could not draw this diagram</p>
        {fallback}
      </>
    );
  }
  return (
    <figure className={styles.diagram}>
      {/* Tap to enlarge: a diagram is an image, so it gets the same pinch zoom. */}
      <ImageThumb boxRef={box} url={url} size="diagram" alt="Diagram" />
      <details>
        <summary>Source</summary>
        {fallback}
      </details>
    </figure>
  );
}
