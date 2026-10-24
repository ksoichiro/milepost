import type { Theme } from "./preferences";

// Only an explicit choice sets the attribute. Without it, tokens.css follows
// prefers-color-scheme, which is what "system" means.
export function applyTheme(pref: Theme): void {
  const root = document.documentElement;
  if (pref === "system") {
    root.removeAttribute("data-theme");
  } else {
    root.setAttribute("data-theme", pref);
  }
}
