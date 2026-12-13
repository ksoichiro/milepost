import { importedPaletteTokens, type ImportedPalette } from "./base16";
import {
  paletteIds,
  paletteVariant,
  type Mode,
  type PaletteId,
  type PaletteTokens,
} from "./palettes";
import type { Theme } from "./preferences";

// Keep in sync with --bg in tokens.css.
const THEME_COLORS = { light: "#ffffff", dark: "#16181b" } as const;
const OVERRIDE_ATTR = "data-milepost-theme-color";
const DARK_QUERY = "(prefers-color-scheme: dark)";

// Every token a palette may have set, so switching back removes all of them.
let applied: (keyof PaletteTokens)[] = [];

function osMode(): Mode {
  // jsdom and very old browsers have no matchMedia; light is the CSS default.
  if (typeof window.matchMedia !== "function") return "light";
  return window.matchMedia(DARK_QUERY).matches ? "dark" : "light";
}

// The static theme-color metas in index.html switch on prefers-color-scheme
// only, so they are wrong when the user picks a theme that differs from the
// OS or a palette with another background. Chrome uses the first matching
// meta, so an unconditional one placed first overrides them; removing it hands
// control back to the OS.
function syncThemeColor(color: string | null): void {
  const head = document.head;
  const existing = head.querySelector(`meta[${OVERRIDE_ATTR}]`);
  if (color === null) {
    existing?.remove();
    return;
  }
  const meta = existing ?? document.createElement("meta");
  meta.setAttribute("name", "theme-color");
  meta.setAttribute(OVERRIDE_ATTR, "");
  meta.setAttribute("content", color);
  if (!existing) head.prepend(meta);
}

// A bundled palette by id, or an imported one from the list; an id that is in
// neither (an entry removed in another tab) is the default.
function resolveTokens(
  id: string,
  mode: Mode,
  imported: readonly ImportedPalette[],
): PaletteTokens | null {
  if ((paletteIds as string[]).includes(id)) return paletteVariant(id as PaletteId, mode);
  const entry = imported.find((candidate) => candidate.id === id);
  return entry?.mode === mode ? importedPaletteTokens(entry) : null;
}

// Only an explicit choice sets data-theme. Without it, tokens.css follows
// prefers-color-scheme, which is what "system" means. A palette other than
// the default is set as inline custom properties over tokens.css; when it has
// no variant for the current mode, tokens.css shows through unchanged.
export function applyTheme(
  pref: Theme,
  palette: string = "default",
  imported: readonly ImportedPalette[] = [],
): void {
  const root = document.documentElement;
  if (pref === "system") {
    root.removeAttribute("data-theme");
  } else {
    root.setAttribute("data-theme", pref);
  }

  const mode = pref === "system" ? osMode() : pref;
  const tokens = resolveTokens(palette, mode, imported);
  for (const name of applied) root.style.removeProperty(`--${name}`);
  applied = [];
  if (tokens === null) {
    root.removeAttribute("data-palette");
  } else {
    root.setAttribute("data-palette", palette);
    for (const [name, value] of Object.entries(tokens) as [keyof PaletteTokens, string][]) {
      root.style.setProperty(`--${name}`, value);
      applied.push(name);
    }
  }

  if (tokens !== null) syncThemeColor(tokens.bg);
  else syncThemeColor(pref === "system" ? null : THEME_COLORS[pref]);
}

// applyTheme, then again whenever the OS switches between light and dark while
// "system" is chosen: CSS follows the OS by itself, the palette variant does
// not. Returns the function that stops listening.
export function followTheme(
  pref: Theme,
  palette: string,
  imported: readonly ImportedPalette[] = [],
): () => void {
  applyTheme(pref, palette, imported);
  if (pref !== "system" || typeof window.matchMedia !== "function") return () => {};
  const list = window.matchMedia(DARK_QUERY);
  const onChange = () => applyTheme(pref, palette, imported);
  list.addEventListener("change", onChange);
  return () => list.removeEventListener("change", onChange);
}
