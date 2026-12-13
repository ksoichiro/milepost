import { readFileSync } from "node:fs";
import { afterEach, expect, test } from "vitest";
import { base16Keys, importedPaletteTokens, type ImportedPalette } from "./base16";
import { paletteIds, palettes, paletteVariant } from "./palettes";
import { applyTheme, followTheme } from "./theme";

type Listener = (event: MediaQueryListEvent) => void;

const originalMatchMedia = window.matchMedia;
let listeners: Listener[] = [];

// jsdom has no matchMedia. This answers the dark-scheme query only, which is
// the one theme.ts asks, and lets a test flip it like the OS would.
function mockColorScheme(dark: boolean): (next: boolean) => void {
  const list = {
    matches: dark,
    media: "(prefers-color-scheme: dark)",
    addEventListener: (_: string, fn: Listener) => listeners.push(fn),
    removeEventListener: (_: string, fn: Listener) => {
      listeners = listeners.filter((entry) => entry !== fn);
    },
  };
  window.matchMedia = (() => list) as unknown as typeof window.matchMedia;
  return (next) => {
    list.matches = next;
    for (const fn of listeners) fn({ matches: next } as MediaQueryListEvent);
  };
}

const findMeta = () =>
  document.head.querySelector<HTMLMetaElement>("meta[data-milepost-theme-color]");
const bg = () => document.documentElement.style.getPropertyValue("--bg");

afterEach(() => {
  applyTheme("system", "default");
  listeners = [];
  if (originalMatchMedia === undefined) Reflect.deleteProperty(window, "matchMedia");
  else window.matchMedia = originalMatchMedia;
});

test("appliesDataThemeForExplicitChoiceOnly", () => {
  const root = document.documentElement;

  applyTheme("dark");
  expect(root).toHaveAttribute("data-theme", "dark");

  applyTheme("light");
  expect(root).toHaveAttribute("data-theme", "light");

  // "system" must leave the attribute off so tokens.css follows the OS.
  applyTheme("system");
  expect(root).not.toHaveAttribute("data-theme");
});

test("syncsThemeColorMetaWithExplicitChoice", () => {
  applyTheme("dark");
  expect(findMeta()?.content).toBe("#16181b");

  applyTheme("light");
  expect(document.head.querySelectorAll("meta[data-milepost-theme-color]")).toHaveLength(1);
  expect(findMeta()?.content).toBe("#ffffff");

  // "system" removes the override so the media-based metas apply again.
  applyTheme("system");
  expect(findMeta()).toBeNull();
});

test("appliesThePaletteVariantForTheMode", () => {
  const root = document.documentElement;

  applyTheme("light", "catppuccin");
  expect(root).toHaveAttribute("data-palette", "catppuccin");
  expect(bg()).toBe("#eff1f5");
  expect(findMeta()?.content).toBe("#eff1f5");

  applyTheme("dark", "catppuccin");
  expect(bg()).toBe("#1e1e2e");
  expect(findMeta()?.content).toBe("#1e1e2e");

  // Back to the default palette, tokens.css applies as is again.
  applyTheme("dark", "default");
  expect(root).not.toHaveAttribute("data-palette");
  expect(bg()).toBe("");
  expect(findMeta()?.content).toBe("#16181b");
});

test("fallsBackToTheDefaultLightForADarkOnlyPalette", () => {
  applyTheme("light", "nord");

  expect(document.documentElement).not.toHaveAttribute("data-palette");
  expect(bg()).toBe("");
  expect(findMeta()?.content).toBe("#ffffff");
});

test("systemPicksTheVariantOfTheOsScheme", () => {
  mockColorScheme(true);
  applyTheme("system", "gruvbox");
  expect(bg()).toBe("#282828");
  // The media-based metas would show the default dark, so an override is set.
  expect(findMeta()?.content).toBe("#282828");

  mockColorScheme(false);
  applyTheme("system", "gruvbox");
  expect(bg()).toBe("#fbf1c7");
  expect(findMeta()?.content).toBe("#fbf1c7");
});

test("followThemeReappliesWhenTheOsSchemeChanges", () => {
  const setDark = mockColorScheme(false);
  const stop = followTheme("system", "tokyo-night");
  expect(bg()).toBe("#e1e2e7");

  setDark(true);
  expect(bg()).toBe("#1a1b26");

  // Dracula has no light variant: the default light from tokens.css shows.
  stop();
  const stopDracula = followTheme("system", "dracula");
  setDark(false);
  expect(bg()).toBe("");
  stopDracula();
  expect(listeners).toHaveLength(0);
});

test("followThemeIgnoresTheOsForAnExplicitMode", () => {
  mockColorScheme(false);
  const stop = followTheme("dark", "solarized");
  expect(bg()).toBe("#002b36");
  expect(listeners).toHaveLength(0);
  stop();
});

// The color custom properties of tokens.css, without the leading "--".
function colorTokensOfCss(): string[] {
  const tokensCss = readFileSync("src/styles/tokens.css", "utf8");
  // The first :root block holds the theme-independent layout tokens, so pick
  // the one that holds the colors.
  const rootBlock =
    [...tokensCss.matchAll(/:root\s*\{([^}]*)\}/g)]
      .map((match) => match[1] ?? "")
      .find((block) => block.includes("--bg:")) ?? "";
  return [...rootBlock.matchAll(/--([\w-]+):/g)]
    .map((match) => match[1] ?? "")
    .filter((name) => !name.startsWith("font-"))
    .sort();
}

// Every variant must set every color token, or a value from the default
// palette would leak into it.
test("everyPaletteVariantDefinesEveryColorToken", () => {
  const colorTokens = colorTokensOfCss();
  expect(colorTokens).toContain("bg");

  for (const id of Object.keys(palettes) as (keyof typeof palettes)[]) {
    for (const mode of ["light", "dark"] as const) {
      const variant = paletteVariant(id, mode);
      if (variant === null) continue;
      expect(Object.keys(variant).sort(), `${id} ${mode}`).toEqual(colorTokens);
    }
  }
});

// A flavor keeps the other mode of its theme, so "system" stays in the theme
// when the OS switches instead of falling back to the default colors.
test("flavorPalettesPairWithTheirThemeCounterpart", () => {
  const pairs = [
    ["catppuccin-frappe", "#eff1f5", "#303446"],
    ["catppuccin-macchiato", "#eff1f5", "#24273a"],
    ["gruvbox-hard", "#f9f5d7", "#1d2021"],
    ["gruvbox-soft", "#f2e5bc", "#32302f"],
    ["tokyo-night-storm", "#e1e2e7", "#24283b"],
    ["tokyo-night-moon", "#e1e2e7", "#222436"],
  ] as const;
  for (const [id, light, dark] of pairs) {
    expect(paletteVariant(id, "light")?.bg, `${id} light`).toBe(light);
    expect(paletteVariant(id, "dark")?.bg, `${id} dark`).toBe(dark);
  }
  expect(paletteVariant("catppuccin-macchiato", "light")).toEqual(
    paletteVariant("catppuccin", "light"),
  );
  expect(paletteVariant("tokyo-night-moon", "light")).toEqual(
    paletteVariant("tokyo-night", "light"),
  );
});

// The settings screen lists the palettes in this order, so a flavor sits
// right after the base palette of its theme.
test("flavorsFollowTheirBasePaletteInTheList", () => {
  expect(paletteIds).toEqual([
    "default",
    "catppuccin",
    "catppuccin-frappe",
    "catppuccin-macchiato",
    "nord",
    "solarized",
    "gruvbox",
    "gruvbox-hard",
    "gruvbox-soft",
    "tokyo-night",
    "tokyo-night-storm",
    "tokyo-night-moon",
    "dracula",
  ]);
});

const imported: ImportedPalette = {
  id: "imported:https://example.test/dark.yaml",
  label: "Example Dark",
  mode: "dark",
  url: "https://example.test/dark.yaml",
  colors: Object.fromEntries(
    base16Keys.map((key, index) => [key, `#1010${index.toString(16).padStart(2, "0")}`]),
  ) as ImportedPalette["colors"],
};

test("appliesAnImportedPaletteInItsModeOnly", () => {
  const root = document.documentElement;

  applyTheme("dark", imported.id, [imported]);
  expect(root).toHaveAttribute("data-palette", imported.id);
  expect(bg()).toBe("#101000");
  expect(root.style.getPropertyValue("--lane-5")).toBe("#10100f");
  expect(findMeta()?.content).toBe("#101000");

  // A dark scheme has no light variant: tokens.css shows through.
  applyTheme("light", imported.id, [imported]);
  expect(root).not.toHaveAttribute("data-palette");
  expect(bg()).toBe("");

  // An id without its entry (removed in another tab, say) is the default.
  applyTheme("dark", imported.id, []);
  expect(bg()).toBe("");
});

test("importedTokensCoverEveryColorToken", () => {
  expect(Object.keys(importedPaletteTokens(imported)).sort()).toEqual(colorTokensOfCss());
});
