import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import styles from "./Markdown.module.css";
import { renderMermaid, svgImageUrl, type DiagramMode } from "./mermaid";

// The resolved color scheme: tokens.css sets color-scheme from data-theme or
// the OS preference, so reading it back covers both.
function currentMode(): DiagramMode {
  return getComputedStyle(document.documentElement).colorScheme === "dark" ? "dark" : "light";
}

function subscribeMode(onChange: () => void): () => void {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
  const media =
    typeof window.matchMedia === "function"
      ? window.matchMedia("(prefers-color-scheme: dark)")
      : undefined;
  media?.addEventListener("change", onChange);
  return () => {
    observer.disconnect();
    media?.removeEventListener("change", onChange);
  };
}

// A ```mermaid fence. `fallback` is the code block react-markdown would have
// drawn; it shows while the library loads and stays when the source does not
// render, so a broken diagram never breaks the rest of the reply.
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
  const url = done?.source === source ? done.url : null;
  if (!url) return <>{fallback}</>;
  return (
    <figure className={styles.diagram}>
      <img src={url} alt="Diagram" />
      <details>
        <summary>Source</summary>
        {fallback}
      </details>
    </figure>
  );
}
