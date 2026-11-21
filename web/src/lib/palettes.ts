export type Mode = "light" | "dark";

export type PaletteId =
  | "default"
  | "catppuccin"
  | "catppuccin-frappe"
  | "catppuccin-macchiato"
  | "nord"
  | "solarized"
  | "gruvbox"
  | "gruvbox-hard"
  | "gruvbox-soft"
  | "tokyo-night"
  | "tokyo-night-storm"
  | "tokyo-night-moon"
  | "dracula";

// The color custom properties of tokens.css, without the leading "--".
type ColorToken =
  | "bg"
  | "bg-raised"
  | "fg"
  | "fg-muted"
  | "fg-faint"
  | "border"
  | "accent"
  | "danger"
  | "p0"
  | "p1"
  | "p2"
  | "p3"
  | "p-none"
  | "ok"
  | "warn"
  | "merged"
  | "overlay"
  | "hl-keyword"
  | "hl-string"
  | "hl-number"
  | "hl-comment"
  | "hl-title"
  | "hl-attr"
  | "diff-add-bg"
  | "diff-del-bg"
  | "lane-4"
  | "lane-5"
  | "lane-6";

export type PaletteTokens = Record<ColorToken, string>;

export type Base = Omit<PaletteTokens, "overlay" | "diff-add-bg" | "diff-del-bg">;

// The overlay and the diff backgrounds are the same recipe in every palette
// (black scrim, translucent ok and danger), as they are in tokens.css.
// Imported palettes (base16.ts) use it too.
export function variant(mode: Mode, base: Base): PaletteTokens {
  const alpha = mode === "light" ? { add: "29", del: "24" } : { add: "2e", del: "2e" };
  return {
    ...base,
    overlay: "rgb(0 0 0 / 40%)",
    "diff-add-bg": `${base.ok}${alpha.add}`,
    "diff-del-bg": `${base.danger}${alpha.del}`,
  };
}

type Palette = { label: string; light?: PaletteTokens; dark?: PaletteTokens };

// Variants shared by more than one palette below: a flavor keeps the other
// mode of its theme, so "system" stays in the theme when the OS switches.
const catppuccinLatte = variant("light", {
  bg: "#eff1f5",
  "bg-raised": "#e6e9ef",
  fg: "#4c4f69",
  "fg-muted": "#6c6f85",
  "fg-faint": "#8c8fa1",
  border: "#ccd0da",
  accent: "#1e66f5",
  danger: "#d20f39",
  p0: "#d20f39",
  p1: "#fe640b",
  p2: "#1e66f5",
  p3: "#7c7f93",
  "p-none": "#acb0be",
  ok: "#40a02b",
  warn: "#df8e1d",
  merged: "#8839ef",
  "hl-keyword": "#8839ef",
  "hl-string": "#40a02b",
  "hl-number": "#fe640b",
  "hl-comment": "#7c7f93",
  "hl-title": "#1e66f5",
  "hl-attr": "#df8e1d",
  "lane-4": "#ea76cb",
  "lane-5": "#e64553",
  "lane-6": "#179299",
});

// Medium contrast, faded accents for light and bright ones for dark. The hard
// and soft palettes change only the backgrounds.
const gruvboxLight: Base = {
  bg: "#fbf1c7",
  "bg-raised": "#f2e5bc",
  fg: "#3c3836",
  "fg-muted": "#7c6f64",
  "fg-faint": "#928374",
  border: "#ebdbb2",
  accent: "#076678",
  danger: "#9d0006",
  p0: "#9d0006",
  p1: "#af3a03",
  p2: "#076678",
  p3: "#928374",
  "p-none": "#bdae93",
  ok: "#79740e",
  warn: "#b57614",
  merged: "#8f3f71",
  "hl-keyword": "#9d0006",
  "hl-string": "#79740e",
  "hl-number": "#8f3f71",
  "hl-comment": "#928374",
  "hl-title": "#427b58",
  "hl-attr": "#b57614",
  "lane-4": "#8f3f71",
  "lane-5": "#af3a03",
  "lane-6": "#427b58",
};

const gruvboxDark: Base = {
  bg: "#282828",
  "bg-raised": "#32302f",
  fg: "#ebdbb2",
  "fg-muted": "#a89984",
  "fg-faint": "#7c6f64",
  border: "#3c3836",
  accent: "#83a598",
  danger: "#fb4934",
  p0: "#fb4934",
  p1: "#fe8019",
  p2: "#83a598",
  p3: "#928374",
  "p-none": "#665c54",
  ok: "#b8bb26",
  warn: "#fabd2f",
  merged: "#d3869b",
  "hl-keyword": "#fb4934",
  "hl-string": "#b8bb26",
  "hl-number": "#d3869b",
  "hl-comment": "#928374",
  "hl-title": "#8ec07c",
  "hl-attr": "#fabd2f",
  "lane-4": "#d3869b",
  "lane-5": "#fe8019",
  "lane-6": "#8ec07c",
};

const tokyoNightDay = variant("light", {
  bg: "#e1e2e7",
  "bg-raised": "#e9e9ec",
  fg: "#3760bf",
  "fg-muted": "#6172b0",
  "fg-faint": "#8990b3",
  border: "#c4c8da",
  accent: "#2e7de9",
  danger: "#f52a65",
  p0: "#f52a65",
  p1: "#b15c00",
  p2: "#2e7de9",
  p3: "#68709a",
  "p-none": "#a8aecb",
  ok: "#587539",
  warn: "#8c6c3e",
  merged: "#9854f1",
  "hl-keyword": "#9854f1",
  "hl-string": "#587539",
  "hl-number": "#b15c00",
  "hl-comment": "#848cb5",
  "hl-title": "#2e7de9",
  "hl-attr": "#007197",
  "lane-4": "#7847bd",
  "lane-5": "#c64343",
  "lane-6": "#387068",
});

// Values come from each project's published palette. Where a palette has no
// color for a slot (a muted text gray, a border), the nearest neutral of the
// palette is used, or one in between when none fits.
export const palettes: Record<PaletteId, Palette> = {
  // tokens.css itself; applying it removes every inline override.
  default: { label: "Default" },
  catppuccin: {
    label: "Catppuccin",
    light: catppuccinLatte,
    // Mocha
    dark: variant("dark", {
      bg: "#1e1e2e",
      "bg-raised": "#181825",
      fg: "#cdd6f4",
      "fg-muted": "#a6adc8",
      "fg-faint": "#7f849c",
      border: "#313244",
      accent: "#89b4fa",
      danger: "#f38ba8",
      p0: "#f38ba8",
      p1: "#fab387",
      p2: "#89b4fa",
      p3: "#9399b2",
      "p-none": "#585b70",
      ok: "#a6e3a1",
      warn: "#f9e2af",
      merged: "#cba6f7",
      "hl-keyword": "#cba6f7",
      "hl-string": "#a6e3a1",
      "hl-number": "#fab387",
      "hl-comment": "#9399b2",
      "hl-title": "#89b4fa",
      "hl-attr": "#f9e2af",
      "lane-4": "#f5c2e7",
      "lane-5": "#eba0ac",
      "lane-6": "#94e2d5",
    }),
  },
  "catppuccin-frappe": {
    label: "Catppuccin Frappé",
    light: catppuccinLatte,
    dark: variant("dark", {
      bg: "#303446",
      "bg-raised": "#292c3c",
      fg: "#c6d0f5",
      "fg-muted": "#a5adce",
      "fg-faint": "#838ba7",
      border: "#414559",
      accent: "#8caaee",
      danger: "#e78284",
      p0: "#e78284",
      p1: "#ef9f76",
      p2: "#8caaee",
      p3: "#949cbb",
      "p-none": "#626880",
      ok: "#a6d189",
      warn: "#e5c890",
      merged: "#ca9ee6",
      "hl-keyword": "#ca9ee6",
      "hl-string": "#a6d189",
      "hl-number": "#ef9f76",
      "hl-comment": "#949cbb",
      "hl-title": "#8caaee",
      "hl-attr": "#e5c890",
      "lane-4": "#f4b8e4",
      "lane-5": "#ea999c",
      "lane-6": "#81c8be",
    }),
  },
  "catppuccin-macchiato": {
    label: "Catppuccin Macchiato",
    light: catppuccinLatte,
    dark: variant("dark", {
      bg: "#24273a",
      "bg-raised": "#1e2030",
      fg: "#cad3f5",
      "fg-muted": "#a5adcb",
      "fg-faint": "#8087a2",
      border: "#363a4f",
      accent: "#8aadf4",
      danger: "#ed8796",
      p0: "#ed8796",
      p1: "#f5a97f",
      p2: "#8aadf4",
      p3: "#939ab7",
      "p-none": "#5b6078",
      ok: "#a6da95",
      warn: "#eed49f",
      merged: "#c6a0f6",
      "hl-keyword": "#c6a0f6",
      "hl-string": "#a6da95",
      "hl-number": "#f5a97f",
      "hl-comment": "#939ab7",
      "hl-title": "#8aadf4",
      "hl-attr": "#eed49f",
      "lane-4": "#f5bde6",
      "lane-5": "#ee99a0",
      "lane-6": "#8bd5ca",
    }),
  },
  nord: {
    label: "Nord",
    dark: variant("dark", {
      bg: "#2e3440",
      "bg-raised": "#3b4252",
      fg: "#eceff4",
      "fg-muted": "#d8dee9",
      "fg-faint": "#7b88a1",
      border: "#434c5e",
      accent: "#88c0d0",
      danger: "#bf616a",
      p0: "#bf616a",
      p1: "#d08770",
      p2: "#88c0d0",
      p3: "#7b88a1",
      "p-none": "#4c566a",
      ok: "#a3be8c",
      warn: "#ebcb8b",
      merged: "#b48ead",
      "hl-keyword": "#81a1c1",
      "hl-string": "#a3be8c",
      "hl-number": "#b48ead",
      "hl-comment": "#7b88a1",
      "hl-title": "#88c0d0",
      "hl-attr": "#8fbcbb",
      "lane-4": "#b48ead",
      "lane-5": "#d08770",
      "lane-6": "#8fbcbb",
    }),
  },
  solarized: {
    label: "Solarized",
    light: variant("light", {
      bg: "#fdf6e3",
      "bg-raised": "#eee8d5",
      fg: "#586e75",
      "fg-muted": "#657b83",
      "fg-faint": "#93a1a1",
      border: "#ddd6c1",
      accent: "#268bd2",
      danger: "#dc322f",
      p0: "#dc322f",
      p1: "#cb4b16",
      p2: "#268bd2",
      p3: "#657b83",
      "p-none": "#93a1a1",
      ok: "#859900",
      warn: "#b58900",
      merged: "#6c71c4",
      "hl-keyword": "#859900",
      "hl-string": "#2aa198",
      "hl-number": "#d33682",
      "hl-comment": "#93a1a1",
      "hl-title": "#268bd2",
      "hl-attr": "#b58900",
      "lane-4": "#6c71c4",
      "lane-5": "#d33682",
      "lane-6": "#2aa198",
    }),
    dark: variant("dark", {
      bg: "#002b36",
      "bg-raised": "#073642",
      fg: "#93a1a1",
      "fg-muted": "#839496",
      "fg-faint": "#657b83",
      border: "#164552",
      accent: "#268bd2",
      danger: "#dc322f",
      p0: "#dc322f",
      p1: "#cb4b16",
      p2: "#268bd2",
      p3: "#839496",
      "p-none": "#586e75",
      ok: "#859900",
      warn: "#b58900",
      merged: "#6c71c4",
      "hl-keyword": "#859900",
      "hl-string": "#2aa198",
      "hl-number": "#d33682",
      "hl-comment": "#657b83",
      "hl-title": "#268bd2",
      "hl-attr": "#b58900",
      "lane-4": "#6c71c4",
      "lane-5": "#d33682",
      "lane-6": "#2aa198",
    }),
  },
  gruvbox: {
    label: "gruvbox",
    light: variant("light", gruvboxLight),
    dark: variant("dark", gruvboxDark),
  },
  "gruvbox-hard": {
    label: "gruvbox hard",
    light: variant("light", { ...gruvboxLight, bg: "#f9f5d7", "bg-raised": "#fbf1c7" }),
    dark: variant("dark", { ...gruvboxDark, bg: "#1d2021", "bg-raised": "#282828" }),
  },
  "gruvbox-soft": {
    label: "gruvbox soft",
    light: variant("light", {
      ...gruvboxLight,
      bg: "#f2e5bc",
      "bg-raised": "#ebdbb2",
      border: "#d5c4a1",
    }),
    dark: variant("dark", {
      ...gruvboxDark,
      bg: "#32302f",
      "bg-raised": "#3c3836",
      border: "#504945",
    }),
  },
  "tokyo-night": {
    label: "Tokyo Night",
    light: tokyoNightDay,
    // Night
    dark: variant("dark", {
      bg: "#1a1b26",
      "bg-raised": "#16161e",
      fg: "#c0caf5",
      "fg-muted": "#828bb8",
      "fg-faint": "#737aa2",
      border: "#292e42",
      accent: "#7aa2f7",
      danger: "#f7768e",
      p0: "#f7768e",
      p1: "#ff9e64",
      p2: "#7aa2f7",
      p3: "#737aa2",
      "p-none": "#414868",
      ok: "#9ece6a",
      warn: "#e0af68",
      merged: "#bb9af7",
      "hl-keyword": "#bb9af7",
      "hl-string": "#9ece6a",
      "hl-number": "#ff9e64",
      "hl-comment": "#565f89",
      "hl-title": "#7aa2f7",
      "hl-attr": "#7dcfff",
      "lane-4": "#9d7cd8",
      "lane-5": "#db4b4b",
      "lane-6": "#73daca",
    }),
  },
  "tokyo-night-storm": {
    label: "Tokyo Night Storm",
    light: tokyoNightDay,
    dark: variant("dark", {
      bg: "#24283b",
      "bg-raised": "#1f2335",
      fg: "#c0caf5",
      "fg-muted": "#a9b1d6",
      "fg-faint": "#737aa2",
      // bg_highlight is too close to the Storm background to read as a line.
      border: "#3b4261",
      accent: "#7aa2f7",
      danger: "#f7768e",
      p0: "#f7768e",
      p1: "#ff9e64",
      p2: "#7aa2f7",
      p3: "#737aa2",
      "p-none": "#414868",
      ok: "#9ece6a",
      warn: "#e0af68",
      merged: "#bb9af7",
      "hl-keyword": "#bb9af7",
      "hl-string": "#9ece6a",
      "hl-number": "#ff9e64",
      "hl-comment": "#565f89",
      "hl-title": "#7aa2f7",
      "hl-attr": "#7dcfff",
      "lane-4": "#9d7cd8",
      "lane-5": "#db4b4b",
      "lane-6": "#73daca",
    }),
  },
  "tokyo-night-moon": {
    label: "Tokyo Night Moon",
    light: tokyoNightDay,
    dark: variant("dark", {
      bg: "#222436",
      "bg-raised": "#1e2030",
      fg: "#c8d3f5",
      "fg-muted": "#a9b1d6",
      "fg-faint": "#737aa2",
      border: "#2f334d",
      accent: "#82aaff",
      danger: "#ff757f",
      p0: "#ff757f",
      p1: "#ff966c",
      p2: "#82aaff",
      p3: "#737aa2",
      "p-none": "#444a73",
      ok: "#c3e88d",
      warn: "#ffc777",
      merged: "#c099ff",
      "hl-keyword": "#c099ff",
      "hl-string": "#c3e88d",
      "hl-number": "#ff966c",
      "hl-comment": "#636da6",
      "hl-title": "#82aaff",
      "hl-attr": "#86e1fc",
      "lane-4": "#fca7ea",
      "lane-5": "#c53b53",
      "lane-6": "#4fd6be",
    }),
  },
  dracula: {
    label: "Dracula",
    dark: variant("dark", {
      bg: "#282a36",
      "bg-raised": "#21222c",
      fg: "#f8f8f2",
      "fg-muted": "#bfc1cc",
      "fg-faint": "#6272a4",
      border: "#44475a",
      accent: "#bd93f9",
      danger: "#ff5555",
      p0: "#ff5555",
      p1: "#ffb86c",
      p2: "#bd93f9",
      p3: "#6272a4",
      "p-none": "#44475a",
      ok: "#50fa7b",
      warn: "#f1fa8c",
      merged: "#ff79c6",
      "hl-keyword": "#ff79c6",
      "hl-string": "#f1fa8c",
      "hl-number": "#bd93f9",
      "hl-comment": "#6272a4",
      "hl-title": "#50fa7b",
      "hl-attr": "#8be9fd",
      "lane-4": "#ff79c6",
      "lane-5": "#ffb86c",
      "lane-6": "#8be9fd",
    }),
  },
};

export const paletteIds = Object.keys(palettes) as PaletteId[];

// null means the palette has no variant for the mode, so tokens.css (the
// default palette of that mode) applies.
export function paletteVariant(id: PaletteId, mode: Mode): PaletteTokens | null {
  return palettes[id][mode] ?? null;
}

// For the settings screen: "Nord (dark only)".
export function paletteLabel(id: PaletteId): string {
  const { label, light, dark } = palettes[id];
  if (id === "default") return label;
  if (light && !dark) return `${label} (light only)`;
  if (dark && !light) return `${label} (dark only)`;
  return label;
}
