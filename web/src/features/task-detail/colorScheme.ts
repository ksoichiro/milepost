import type { DiagramMode } from "./mermaid";

// The resolved color scheme: tokens.css sets color-scheme from data-theme or
// the OS preference, so reading it back covers both.
export function currentMode(): DiagramMode {
  return getComputedStyle(document.documentElement).colorScheme === "dark" ? "dark" : "light";
}

export function subscribeMode(onChange: () => void): () => void {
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
