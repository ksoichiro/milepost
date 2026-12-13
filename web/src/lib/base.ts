// The server injects these meta tags into index.html (see internal/server).
// They are absent under `pnpm dev` and in tests, where the app lives at "/".

function metaContent(doc: Document, name: string): string | null {
  return doc.querySelector(`meta[name="${name}"]`)?.getAttribute("content") ?? null;
}

export function readBase(doc: Document): string {
  const content = metaContent(doc, "milepost-base");
  if (content === null || content === "") return "/";
  return content.endsWith("/") ? content : `${content}/`;
}

export function readInstanceLabel(doc: Document): string | null {
  const content = metaContent(doc, "milepost-instance");
  return content === null || content === "" ? null : content;
}

export const basePath = readBase(document);
export const instanceLabel = readInstanceLabel(document);

export function instanceTitle(label: string | null): string {
  return label === null ? "milepost" : `${label} · milepost`;
}

// The router wants no trailing slash, except for the root itself.
export function routerBasepath(base: string): string {
  return base === "/" ? "/" : base.replace(/\/$/, "");
}

export function appUrl(path: string): string {
  return `${location.origin}${basePath}${path.replace(/^\//, "")}`;
}

// Previews on one origin share localStorage, so each base gets its own keys.
// The root base keeps the bare names so production data is untouched.
export function storageKey(name: string, base: string = basePath): string {
  return base === "/" ? name : `${name}@${base}`;
}
