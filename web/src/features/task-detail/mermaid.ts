// Mermaid diagrams in Markdown (```mermaid fences). The library is large, so it
// loads on the first diagram, never with the entry bundle.

export type DiagramMode = "light" | "dark";

let queue: Promise<unknown> = Promise.resolve();
let counter = 0;

// mermaid keeps its configuration in module state, so two renders with
// different modes must not interleave. One at a time is fast enough for the
// few diagrams a reply has.
function serial<T>(run: () => Promise<T>): Promise<T> {
  const next = queue.then(run, run);
  queue = next.catch(() => undefined);
  return next;
}

// The SVG of a diagram, or null when the source does not parse or the library
// cannot load (offline before it was cached). The caller then keeps showing
// the code block.
export function renderMermaid(source: string, mode: DiagramMode): Promise<string | null> {
  return serial(async () => {
    const id = `milepost-mermaid-${++counter}`;
    try {
      const { default: mermaid } = await import("mermaid");
      mermaid.initialize({
        startOnLoad: false,
        // strict escapes HTML in labels and drops click handlers. The SVG is
        // shown as an image as well (svgImageUrl), so even markup that gets
        // through never runs.
        securityLevel: "strict",
        // Labels are plain SVG text because no HTML label plugin is registered.
        // Keep it that way: an image cannot show labels drawn in a
        // foreignObject with the page's fonts.
        suppressErrorRendering: true,
        theme: mode === "dark" ? "dark" : "default",
        darkMode: mode === "dark",
        fontFamily: "system-ui, -apple-system, sans-serif",
      });
      const { svg } = await mermaid.render(id, source);
      return svg;
    } catch (error) {
      // The UI only says that the diagram failed; the reason is for whoever
      // opens the console (a syntax mermaid does not know, or a chunk that
      // did not load).
      console.warn("milepost: mermaid diagram did not render", error);
      return null;
    } finally {
      // A failed render can leave its scratch element in the body.
      document.getElementById(id)?.remove();
      document.getElementById(`d${id}`)?.remove();
    }
  });
}

// A data URL that shows the SVG as an image. An image never runs scripts or
// event handlers and cannot reach the page, which is what keeps a diagram an
// agent wrote from injecting anything. The root gets the size of its viewBox:
// mermaid writes width="100%", which an image has nothing to resolve against.
export function svgImageUrl(svg: string): string | null {
  const doc = new DOMParser().parseFromString(svg, "image/svg+xml");
  const root = doc.documentElement;
  if (root.nodeName !== "svg" || doc.getElementsByTagName("parsererror").length > 0) {
    console.warn("milepost: mermaid returned markup that is not SVG");
    return null;
  }
  const box = (root.getAttribute("viewBox") ?? "")
    .trim()
    .split(/[\s,]+/)
    .map(Number);
  if (box.length === 4 && box.every(Number.isFinite) && box[2]! > 0 && box[3]! > 0) {
    root.setAttribute("width", String(Math.ceil(box[2]!)));
    root.setAttribute("height", String(Math.ceil(box[3]!)));
    // Only the width limit goes. The rest of the style holds the custom
    // properties that the shapes take their colors, lines and font from.
    root.style.removeProperty("max-width");
    if (root.style.length === 0) root.removeAttribute("style");
  }
  const text = new XMLSerializer().serializeToString(root);
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(text)}`;
}
