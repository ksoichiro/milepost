import { defaultFontSize, type Preferences } from "./preferences";

const generic = new Set([
  "serif",
  "sans-serif",
  "monospace",
  "cursive",
  "fantasy",
  "system-ui",
  "ui-serif",
  "ui-sans-serif",
  "ui-monospace",
  "ui-rounded",
  "math",
  "emoji",
  "fangsong",
]);

// Turns what the user typed into a font-family list that cannot break out of
// its declaration: names are quoted, and an entry with characters that have a
// meaning in CSS is dropped instead of escaped. null means nothing usable.
export function fontStack(input: string): string | null {
  const names = input
    .split(",")
    .map((name) =>
      name
        .trim()
        .replace(/^(["'])(.*)\1$/, "$2")
        .trim(),
    )
    .filter((name) => name !== "" && !/["'\;{}()<>]/.test(name))
    .map((name) => (generic.has(name.toLowerCase()) ? name.toLowerCase() : `"${name}"`));
  return names.length > 0 ? names.join(", ") : null;
}

// The user's list goes first and the stack from tokens.css stays behind it, so
// a name that is not installed still falls back to the system fonts. Without a
// choice the properties are removed and tokens.css applies as is.
export function applyFonts(pref: Pick<Preferences, "fontSans" | "fontMono" | "fontSize">): void {
  const style = document.documentElement.style;
  for (const [token, input] of [
    ["sans", pref.fontSans],
    ["mono", pref.fontMono],
  ] as const) {
    const stack = fontStack(input);
    if (stack === null) {
      style.removeProperty(`--font-${token}`);
    } else {
      style.setProperty(`--font-${token}`, `${stack}, var(--font-${token}-default)`);
    }
  }
  if (pref.fontSize === defaultFontSize) {
    style.removeProperty("--font-scale");
  } else {
    style.setProperty("--font-scale", String(pref.fontSize / defaultFontSize));
  }
}
