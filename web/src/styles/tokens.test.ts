import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// A ratchet for the design tokens (docs/superpowers/specs/2026-12-01-fuda-design-tokens-design.md).
// Each ceiling is the number of literals that a token replaces and that are
// still in the CSS files under src (tokens.css itself is skipped). A replacement task lowers its ceiling in the same
// commit. Never raise one: use the token instead.
const ceilings: Record<string, number> = {
  radius: 224,
  space: 607,
  fontSize: 302,
  fontWeight: 57,
  shadow: 11,
  zIndex: 53,
  pageWidth: 7,
  breakpoint: 1,
};

const srcDir = join(__dirname, "..");
// tokens.css is where the values are defined.
const tokensFile = join("styles", "tokens.css");

function cssFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name);
    if (e.isDirectory()) return cssFiles(path);
    return e.name.endsWith(".css") ? [path] : [];
  });
}

interface Hit {
  where: string;
  text: string;
}

// Blank out comments but keep newlines so line numbers stay right.
function stripComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, " "));
}

function lineAt(css: string, index: number): number {
  return css.slice(0, index).split("\n").length;
}

// A length with a unit and a non-zero amount, outside var(...).
function hasLiteralLength(value: string): boolean {
  const noVars = value.replace(/var\([^)]*\)/g, "");
  return /(?<![\w.-])-?(?:\d+\.?\d*|\.\d+)(?:px|em|rem|%)/.test(
    noVars.replace(/(?<![\w.-])0(?:\.0+)?(?:px|em|rem|%)?(?![\w.])/g, ""),
  );
}

const spaceProp = /^(gap|row-gap|column-gap|padding(-[a-z]+)*|margin(-[a-z]+)*)$/;
const radiusProp = /^border(-[a-z]+)*-radius$/;
const pageWidths = /\b(560|640|720|880)px\b/;
const allowedMedia = new Set([767, 768, 1023, 1024]);

function scan(): Record<string, Hit[]> {
  const hits: Record<string, Hit[]> = Object.fromEntries(Object.keys(ceilings).map((k) => [k, []]));
  const add = (kind: string, file: string, css: string, index: number, text: string) => {
    hits[kind]?.push({ where: `${file}:${lineAt(css, index)}`, text: text.trim() });
  };

  for (const path of cssFiles(srcDir)) {
    const file = path.slice(srcDir.length + 1);
    if (file === tokensFile) continue;
    const css = stripComments(readFileSync(path, "utf8"));

    for (const m of css.matchAll(/([\w-]+)\s*:\s*([^;{}]+)(?:;|(?=\}))/g)) {
      const prop = m[1] ?? "";
      const value = m[2] ?? "";
      const at = m.index ?? 0;
      const text = `${prop}: ${value}`;
      if (radiusProp.test(prop) && hasLiteralLength(value)) add("radius", file, css, at, text);
      else if (spaceProp.test(prop) && hasLiteralLength(value)) add("space", file, css, at, text);
      else if (prop === "font-size" && hasLiteralLength(value))
        add("fontSize", file, css, at, text);
      else if (prop === "font-weight" && /^\s*\d+\s*$/.test(value))
        add("fontWeight", file, css, at, text);
      else if (
        prop === "box-shadow" &&
        !/^\s*(none|inherit|initial|unset)\s*$/.test(value) &&
        !/^\s*var\(/.test(value)
      )
        add("shadow", file, css, at, text);
      else if (prop === "z-index" && /^\s*-?\d+\s*$/.test(value) && Number(value) !== 0)
        add("zIndex", file, css, at, text);
      else if (prop === "max-width" && pageWidths.test(value))
        add("pageWidth", file, css, at, text);
    }

    for (const m of css.matchAll(/@media\s+([^{]+)\{/g)) {
      const cond = m[1] ?? "";
      for (const w of cond.matchAll(/width\s*(?:[<>]=?|:)\s*(\d+)px|(\d+)px\s*[<>]=?\s*width/g)) {
        const n = Number(w[1] ?? w[2]);
        if (!allowedMedia.has(n))
          add("breakpoint", file, css, m.index ?? 0, `@media ${cond.trim()}`);
      }
    }
  }
  return hits;
}

const hits = scan();

for (const [kind, ceiling] of Object.entries(ceilings)) {
  test(`${kind}LiteralsStayAtOrBelowCeiling`, () => {
    const found = hits[kind] ?? [];
    const list = found.map((h) => `${h.where}  ${h.text}`).join("\n");
    expect(
      found.length,
      `${kind}: ${found.length} literals, ceiling ${ceiling}\n${list}`,
    ).toBeLessThanOrEqual(ceiling);
  });
}
