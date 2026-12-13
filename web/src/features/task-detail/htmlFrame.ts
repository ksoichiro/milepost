import type { DiagramMode } from "./mermaid";

// External loads are blocked: the frame has no network, so an agent cannot
// send data out or pull in code. The page sends no CSP header, and one would
// not govern a srcdoc frame, so the policy travels in the document itself.
const policy =
  "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
  "img-src data:; form-action 'none'; base-uri 'none'";

// The tokens.css variables an agent can use as var(--name).
export const themeVariables = [
  "--bg",
  "--bg-raised",
  "--fg",
  "--fg-muted",
  "--fg-faint",
  "--border",
  "--accent",
  "--danger",
  "--ok",
  "--warn",
  "--merged",
  "--font-sans",
  "--font-mono",
] as const;

export const heightMessage = "milepost-html-height";

// Posts the body height to the page. The frame has an opaque origin, so the
// page tells frames apart by event.source, and `id` only pairs a message with
// the block that asked for it.
function heightScript(id: string): string {
  return (
    "<script>(function(){var id=" +
    JSON.stringify(id) +
    ",t=" +
    JSON.stringify(heightMessage) +
    ";function s(){parent.postMessage({type:t,id:id,height:Math.ceil(document.body.getBoundingClientRect().height)},'*');}" +
    "new ResizeObserver(s).observe(document.body);addEventListener('load',s);s();})();</script>"
  );
}

export function buildSrcdoc(
  source: string,
  id: string,
  mode: DiagramMode,
  variables: Record<string, string>,
): string {
  const declarations = Object.entries(variables)
    .filter(([, value]) => value !== "")
    // A value comes from the page's own stylesheet, but a stray brace or
    // closing tag must still not end the style block.
    .map(([name, value]) => `${name}:${value.replace(/[<>{}]/g, "")};`)
    .join("");
  return (
    `<!doctype html><html><head><meta charset="utf-8">` +
    `<meta http-equiv="Content-Security-Policy" content="${policy}">` +
    `<style>:root{color-scheme:${mode};${declarations}}` +
    `body{margin:0;padding:8px;background:var(--bg);color:var(--fg);` +
    `font-family:var(--font-sans,system-ui,sans-serif);font-size:14px}</style></head>` +
    `<body>${source}${heightScript(id)}</body></html>`
  );
}
