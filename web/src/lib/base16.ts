import { variant, type Mode, type PaletteTokens } from "./palettes";

export const base16Keys = [
  "base00",
  "base01",
  "base02",
  "base03",
  "base04",
  "base05",
  "base06",
  "base07",
  "base08",
  "base09",
  "base0A",
  "base0B",
  "base0C",
  "base0D",
  "base0E",
  "base0F",
] as const;

type Base16Key = (typeof base16Keys)[number];

// "#rrggbb", lower case.
export type Base16Colors = Record<Base16Key, string>;

export type ImportedPaletteId = `imported:${string}`;

// What the preferences keep of an imported scheme: the raw colors, not the
// tokens, so a later change to the mapping reaches palettes imported before it.
export type ImportedPalette = {
  id: ImportedPaletteId;
  label: string;
  mode: Mode;
  // As typed, so importing it again finds this entry.
  url: string;
  colors: Base16Colors;
};

export type Base16Scheme = { name: string; mode: Mode; colors: Base16Colors };

const hexColor = /^#[0-9a-f]{6}$/;
const maxFileLength = 64 * 1024;

function unquote(raw: string): string {
  const value = raw.trim();
  const quoted = /^(["'])(.*?)\1/.exec(value);
  if (quoted) return quoted[2] ?? "";
  // Unquoted, a # starts a comment, as in YAML.
  return value.replace(/(^|\s)#.*$/, "").trim();
}

// WCAG relative luminance of "#rrggbb".
function luminance(color: string): number {
  const channel = (offset: number) => {
    const c = parseInt(color.slice(offset, offset + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5);
}

// base16 schemes are flat key: value YAML (the current format nests the
// colors under palette:, the older one has them at the top), so a line reader
// covers both without a YAML dependency. null means not a base16 scheme.
export function parseBase16(text: string): Base16Scheme | null {
  const found: Partial<Record<string, string>> = {};
  for (const line of text.split(/\r?\n/)) {
    const match = /^\s*([A-Za-z0-9_-]+)\s*:(.*)$/.exec(line);
    if (!match) continue;
    const key = match[1] ?? "";
    // base0a and base0A both appear in the wild.
    const normalized = /^base0[0-9a-f]$/i.test(key) ? `base0${key.slice(5).toUpperCase()}` : key;
    found[normalized] = unquote(match[2] ?? "");
  }
  const colors: Partial<Base16Colors> = {};
  for (const key of base16Keys) {
    const raw = found[key]?.toLowerCase() ?? "";
    const color = raw.startsWith("#") ? raw : `#${raw}`;
    if (!hexColor.test(color)) return null;
    colors[key] = color;
  }
  const complete = colors as Base16Colors;
  const declared = found.variant;
  // 0.179 is where black and white text have the same contrast.
  const mode: Mode =
    declared === "light" || declared === "dark"
      ? declared
      : luminance(complete.base00) > 0.179
        ? "light"
        : "dark";
  const name = found.name || found.scheme || "Imported palette";
  return { name, mode, colors: complete };
}

// The base16 styling guideline: base00 to base07 run from background to
// foreground, base08 to base0F are red, orange, yellow, green, cyan, blue,
// purple and brown. The syntax colors match the bundled palettes.
export function importedPaletteTokens({ colors: c, mode }: ImportedPalette): PaletteTokens {
  return variant(mode, {
    bg: c.base00,
    "bg-raised": c.base01,
    border: c.base02,
    fg: c.base05,
    "fg-muted": c.base04,
    "fg-faint": c.base03,
    accent: c.base0D,
    danger: c.base08,
    p0: c.base08,
    p1: c.base09,
    p2: c.base0D,
    p3: c.base04,
    "p-none": c.base03,
    ok: c.base0B,
    warn: c.base0A,
    merged: c.base0E,
    "hl-keyword": c.base0E,
    "hl-string": c.base0B,
    "hl-number": c.base09,
    "hl-comment": c.base03,
    "hl-title": c.base0D,
    "hl-attr": c.base0A,
    "lane-4": c.base0E,
    "lane-5": c.base0F,
    "lane-6": c.base0C,
  });
}

// Same wording as the bundled palettes that have one variant.
export function importedPaletteLabel(palette: ImportedPalette): string {
  return `${palette.label} (${palette.mode} only)`;
}

// For values read back from localStorage: the colors end up in inline styles,
// so anything but "#rrggbb" is refused.
export function isImportedPalette(value: unknown): value is ImportedPalette {
  if (typeof value !== "object" || value === null) return false;
  const { id, label, mode, url, colors } = value as Record<string, unknown>;
  if (typeof id !== "string" || !id.startsWith("imported:")) return false;
  if (typeof label !== "string" || typeof url !== "string") return false;
  if (mode !== "light" && mode !== "dark") return false;
  if (typeof colors !== "object" || colors === null) return false;
  const record = colors as Record<string, unknown>;
  return base16Keys.every((key) => {
    const color = record[key];
    return typeof color === "string" && hexColor.test(color);
  });
}

// https only, like font stylesheets (fonts.ts imports preferences.ts, which
// imports this file, hence no shared helper). A GitHub file page is HTML
// without CORS headers, so its raw file is fetched instead. null means
// unusable.
export function schemeUrl(input: string): string | null {
  const url = input.trim();
  if (url === "" || url.length > 2048) return null;
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return null;
  }
  if (parsed.protocol !== "https:") return null;
  const blob = /^\/([^/]+)\/([^/]+)\/blob\/(.+)$/.exec(parsed.pathname);
  if (parsed.hostname === "github.com" && blob) {
    return `https://raw.githubusercontent.com/${blob[1]}/${blob[2]}/${blob[3]}`;
  }
  return url;
}

// Fetches and converts a scheme. The error messages are shown as they are.
export async function fetchScheme(
  input: string,
  fetcher: typeof fetch = fetch,
): Promise<ImportedPalette> {
  const url = schemeUrl(input);
  if (url === null) throw new Error("Enter an https:// URL");
  let response: Response;
  try {
    // No cookies or token: the file comes from someone else's server.
    response = await fetcher(url, { credentials: "omit" });
  } catch {
    throw new Error(
      "Could not load this URL. The server must allow cross-origin requests (raw.githubusercontent.com does).",
    );
  }
  if (!response.ok) throw new Error(`The server answered ${response.status}.`);
  const text = await response.text();
  const scheme = text.length > maxFileLength ? null : parseBase16(text);
  if (scheme === null) {
    throw new Error("Not a base16 scheme: base00 to base0F must all be hex colors.");
  }
  const typed = input.trim();
  return {
    id: `imported:${typed}`,
    label: scheme.name,
    mode: scheme.mode,
    url: typed,
    colors: scheme.colors,
  };
}
