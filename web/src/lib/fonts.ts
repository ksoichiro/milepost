import { getFontStatus, setFontStatus, type FontSlot } from "./fontStatus";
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
export function applyFonts(
  pref: Pick<Preferences, "fontSans" | "fontMono" | "fontSize"> &
    Partial<Pick<Preferences, "fontSansUrl" | "fontMonoUrl">>,
): void {
  const style = document.documentElement.style;
  for (const [token, input, url] of [
    ["sans", pref.fontSans, pref.fontSansUrl ?? ""],
    ["mono", pref.fontMono, pref.fontMonoUrl ?? ""],
  ] as const) {
    // A stylesheet alone changes nothing, since the family has to be named.
    // Google Fonts URLs say which family they carry, so an empty name takes it.
    const stack = fontStack(input) ?? fontStack(googleFontFamily(url) ?? "");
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

const maxUrlLength = 2048;

// The first family of a Google Fonts css or css2 URL, or null for any other
// host or a URL without one.
export function googleFontFamily(input: string): string | null {
  const url = webFontUrl(input);
  if (url === null) return null;
  const parsed = new URL(url);
  if (parsed.hostname !== "fonts.googleapis.com") return null;
  // css uses family=A|B and css2 repeats family=A:wght@400&family=B.
  const value = parsed.searchParams.get("family");
  const name = value?.split("|")[0]?.split(":")[0]?.trim();
  return name ? name : null;
}

// Only https stylesheets are linked, so a typed value cannot become a
// javascript: or data: URL or a mixed-content request. null means unusable.
export function webFontUrl(input: string): string | null {
  const url = input.trim();
  if (url === "" || url.length > maxUrlLength) return null;
  try {
    return new URL(url).protocol === "https:" ? url : null;
  } catch {
    return null;
  }
}

function applySlot(slot: FontSlot, input: string): void {
  const url = webFontUrl(input);
  const existing = document.head.querySelector<HTMLLinkElement>(
    `link[data-milepost-font="${slot}"]`,
  );
  if (url === null) {
    existing?.remove();
    setFontStatus(slot, "idle");
    return;
  }
  // getAttribute, not .href, which the browser resolves against the page.
  // A failed link is replaced, because it never retries on its own.
  if (existing?.getAttribute("href") === url && getFontStatus(slot) !== "error") return;
  existing?.remove();
  const link = document.createElement("link");
  link.rel = "stylesheet";
  link.crossOrigin = "anonymous";
  link.setAttribute("data-milepost-font", slot);
  link.href = url;
  // A replaced link can still fire load or error late, and that must not
  // overwrite the status of the link that replaced it.
  const settle = (status: "loaded" | "error") => () => {
    if (link.isConnected) setFontStatus(slot, status);
  };
  link.addEventListener("load", settle("loaded"));
  link.addEventListener("error", settle("error"));
  setFontStatus(slot, "loading");
  document.head.append(link);
}

// Loads the stylesheet of a slot again, for the Retry button after an error.
export function retryFontStylesheet(slot: FontSlot, url: string): void {
  applySlot(slot, url);
}

export function applyFontStylesheets(pref: Pick<Preferences, "fontSansUrl" | "fontMonoUrl">): void {
  applySlot("sans", pref.fontSansUrl);
  applySlot("mono", pref.fontMonoUrl);
}
