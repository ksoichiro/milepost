import { describe, expect, it, vi } from "vitest";
import {
  fetchScheme,
  importedPaletteLabel,
  importedPaletteTokens,
  isImportedPalette,
  parseBase16,
  schemeUrl,
  type ImportedPalette,
} from "./base16";

// base16-default-dark by Chris Kempson, in the current tinted-theming format.
const defaultDark = `system: "base16"
name: "Default Dark"
author: "Chris Kempson (https://github.com/chriskempson)"
variant: "dark"
palette:
  base00: "#181818" # background
  base01: "#282828"
  base02: "#383838"
  base03: "#585858"
  base04: "#b8b8b8"
  base05: "#d8d8d8"
  base06: "#e8e8e8"
  base07: "#f8f8f8"
  base08: "#ab4642"
  base09: "#dc9656"
  base0A: "#f7ca88"
  base0B: "#a1b56c"
  base0C: "#86c1b9"
  base0D: "#7cafc2"
  base0E: "#ba8baf"
  base0F: "#a16946"
`;

// base16-default-light in the older flat format: scheme:, bare hex, no variant.
const defaultLightLegacy = `scheme: 'Default Light'
author: 'Chris Kempson (http://chriskempson.com)'
base00: "f8f8f8"
base01: "e8e8e8"
base02: "d8d8d8"
base03: "b8b8b8"
base04: "585858"
base05: "383838"
base06: "282828"
base07: "181818"
base08: "ab4642"
base09: "dc9656"
base0A: "f7ca88"
base0B: "a1b56c"
base0C: "86c1b9"
base0D: "7cafc2"
base0E: "ba8baf"
base0F: "a16946"
`;

describe("parseBase16", () => {
  it("reads the tinted-theming format", () => {
    const scheme = parseBase16(defaultDark);
    expect(scheme?.name).toBe("Default Dark");
    expect(scheme?.mode).toBe("dark");
    expect(scheme?.colors.base00).toBe("#181818");
    expect(scheme?.colors.base0F).toBe("#a16946");
  });

  it("reads the flat format and tells the variant from base00", () => {
    const scheme = parseBase16(defaultLightLegacy);
    expect(scheme?.name).toBe("Default Light");
    expect(scheme?.mode).toBe("light");
    expect(scheme?.colors.base0A).toBe("#f7ca88");
  });

  it("guesses dark from a dark base00 without a variant", () => {
    const scheme = parseBase16(defaultDark.replace('variant: "dark"\n', ""));
    expect(scheme?.mode).toBe("dark");
  });

  it("prefers the declared variant over the guess", () => {
    const scheme = parseBase16(defaultDark.replace('variant: "dark"', "variant: light"));
    expect(scheme?.mode).toBe("light");
  });

  it("ignores the extra colors of base24", () => {
    const scheme = parseBase16(`${defaultDark}  base10: "#101010"\n  base17: "#171717"\n`);
    expect(Object.keys(scheme?.colors ?? {})).toHaveLength(16);
  });

  it("accepts lower-case hex keys and upper-case values", () => {
    const scheme = parseBase16(defaultDark.replace('base0A: "#f7ca88"', "base0a: '#F7CA88'"));
    expect(scheme?.colors.base0A).toBe("#f7ca88");
  });

  it("rejects a file with a missing or malformed color", () => {
    expect(parseBase16(defaultDark.replace(/ {2}base0F.*\n/, ""))).toBeNull();
    expect(parseBase16(defaultDark.replace('"#a16946"', '"red"'))).toBeNull();
    expect(parseBase16("<html>not found</html>")).toBeNull();
  });

  it("falls back to a generic name", () => {
    expect(parseBase16(defaultDark.replace('name: "Default Dark"\n', ""))?.name).toBe(
      "Imported palette",
    );
  });
});

const palette = (text: string): ImportedPalette => {
  const scheme = parseBase16(text);
  if (scheme === null) throw new Error("fixture does not parse");
  return {
    id: "imported:https://example.test/x.yaml",
    label: scheme.name,
    mode: scheme.mode,
    url: "https://example.test/x.yaml",
    colors: scheme.colors,
  };
};

describe("importedPaletteTokens", () => {
  it("maps the colors after the base16 styling guideline", () => {
    expect(importedPaletteTokens(palette(defaultDark))).toEqual({
      bg: "#181818",
      "bg-raised": "#282828",
      border: "#383838",
      fg: "#d8d8d8",
      "fg-muted": "#b8b8b8",
      "fg-faint": "#585858",
      accent: "#7cafc2",
      danger: "#ab4642",
      p0: "#ab4642",
      p1: "#dc9656",
      p2: "#7cafc2",
      p3: "#b8b8b8",
      "p-none": "#585858",
      ok: "#a1b56c",
      warn: "#f7ca88",
      merged: "#ba8baf",
      overlay: "rgb(0 0 0 / 40%)",
      "hl-keyword": "#ba8baf",
      "hl-string": "#a1b56c",
      "hl-number": "#dc9656",
      "hl-comment": "#585858",
      "hl-title": "#7cafc2",
      "hl-attr": "#f7ca88",
      "diff-add-bg": "#a1b56c2e",
      "diff-del-bg": "#ab46422e",
      "lane-4": "#ba8baf",
      "lane-5": "#a16946",
      "lane-6": "#86c1b9",
    });
  });

  it("uses the light diff recipe for a light scheme", () => {
    const tokens = importedPaletteTokens(palette(defaultLightLegacy));
    expect(tokens["diff-add-bg"]).toBe("#a1b56c29");
    expect(tokens["diff-del-bg"]).toBe("#ab464224");
  });
});

describe("importedPaletteLabel", () => {
  it("names the only variant", () => {
    expect(importedPaletteLabel(palette(defaultDark))).toBe("Default Dark (dark only)");
    expect(importedPaletteLabel(palette(defaultLightLegacy))).toBe("Default Light (light only)");
  });
});

describe("isImportedPalette", () => {
  it("accepts a stored palette and rejects broken ones", () => {
    const good = palette(defaultDark);
    expect(isImportedPalette(good)).toBe(true);
    expect(isImportedPalette(JSON.parse(JSON.stringify(good)))).toBe(true);
    expect(isImportedPalette({ ...good, id: "nord" })).toBe(false);
    expect(isImportedPalette({ ...good, mode: "dim" })).toBe(false);
    expect(isImportedPalette({ ...good, label: 3 })).toBe(false);
    expect(isImportedPalette({ ...good, colors: { ...good.colors, base00: "red;" } })).toBe(false);
    const missing: Partial<ImportedPalette["colors"]> = { ...good.colors };
    delete missing.base05;
    expect(isImportedPalette({ ...good, colors: missing })).toBe(false);
    expect(isImportedPalette(null)).toBe(false);
  });
});

describe("schemeUrl", () => {
  it("accepts https only", () => {
    expect(schemeUrl(" https://example.test/a.yaml ")).toBe("https://example.test/a.yaml");
    expect(schemeUrl("http://example.test/a.yaml")).toBeNull();
    expect(schemeUrl("javascript:alert(1)")).toBeNull();
    expect(schemeUrl("not a url")).toBeNull();
    expect(schemeUrl("")).toBeNull();
  });

  it("reads a GitHub file page from raw.githubusercontent.com", () => {
    expect(
      schemeUrl("https://github.com/tinted-theming/schemes/blob/spec-0.11/base16/nord.yaml"),
    ).toBe("https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11/base16/nord.yaml");
  });
});

describe("fetchScheme", () => {
  const url = "https://example.test/default-dark.yaml";

  it("returns the palette of a scheme", async () => {
    const fetcher = vi.fn().mockResolvedValue(new Response(defaultDark));
    const imported = await fetchScheme(url, fetcher);
    expect(fetcher).toHaveBeenCalledWith(url, expect.objectContaining({ credentials: "omit" }));
    expect(imported).toEqual({
      id: `imported:${url}`,
      label: "Default Dark",
      mode: "dark",
      url,
      colors: expect.objectContaining({ base00: "#181818" }) as unknown,
    });
  });

  it("fetches the raw file for a GitHub page and keeps the typed URL", async () => {
    const page = "https://github.com/o/r/blob/main/s.yaml";
    const fetcher = vi.fn().mockResolvedValue(new Response(defaultDark));
    const imported = await fetchScheme(page, fetcher);
    expect(fetcher).toHaveBeenCalledWith(
      "https://raw.githubusercontent.com/o/r/main/s.yaml",
      expect.anything(),
    );
    expect(imported.url).toBe(page);
  });

  it("explains each failure", async () => {
    await expect(fetchScheme("http://example.test/a.yaml")).rejects.toThrow(
      "Enter an https:// URL",
    );
    await expect(fetchScheme(url, vi.fn().mockRejectedValue(new TypeError("x")))).rejects.toThrow(
      /Could not load this URL/,
    );
    await expect(
      fetchScheme(url, vi.fn().mockResolvedValue(new Response("", { status: 404 }))),
    ).rejects.toThrow("The server answered 404.");
    await expect(
      fetchScheme(url, vi.fn().mockResolvedValue(new Response("<html></html>"))),
    ).rejects.toThrow(/Not a base16 scheme/);
  });
});
