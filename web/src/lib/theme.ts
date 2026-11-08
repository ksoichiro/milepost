import type { Theme } from "./preferences";

// Keep in sync with --bg in tokens.css.
const THEME_COLORS = { light: "#ffffff", dark: "#16181b" } as const;
const OVERRIDE_ATTR = "data-fuda-theme-color";

// The static theme-color metas in index.html switch on prefers-color-scheme
// only, so they are wrong when the user picks a theme that differs from the
// OS. Chrome uses the first matching meta, so an unconditional one placed
// first overrides them; removing it hands control back to the OS.
function syncThemeColor(pref: Theme): void {
  const head = document.head;
  const existing = head.querySelector(`meta[${OVERRIDE_ATTR}]`);
  if (pref === "system") {
    existing?.remove();
    return;
  }
  const meta = existing ?? document.createElement("meta");
  meta.setAttribute("name", "theme-color");
  meta.setAttribute(OVERRIDE_ATTR, "");
  meta.setAttribute("content", THEME_COLORS[pref]);
  if (!existing) head.prepend(meta);
}

// Only an explicit choice sets the attribute. Without it, tokens.css follows
// prefers-color-scheme, which is what "system" means.
export function applyTheme(pref: Theme): void {
  const root = document.documentElement;
  if (pref === "system") {
    root.removeAttribute("data-theme");
  } else {
    root.setAttribute("data-theme", pref);
  }
  syncThemeColor(pref);
}
