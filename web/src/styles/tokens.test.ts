import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// A ratchet for the design tokens (docs/superpowers/specs/2026-12-01-fuda-design-tokens-design.md).
// Each ceiling is the number of literals that a token replaces and that are
// still in the CSS files under src (tokens.css itself is skipped). A replacement task lowers its ceiling in the same
// commit. Never raise one: use the token instead.
const ceilings: Record<string, number> = {
  radius: 0,
  space: 0,
  fontSize: 0,
  fontWeight: 0,
  shadow: 0,
  zIndex: 53,
  pageWidth: 7,
  breakpoint: 1,
};

// Spacing declarations that stay literal: 1px optical corrections, layout
// dimensions (icon columns, indents) and em values that follow their own
// text. Matched as "<file>: <declaration>" so a new literal still fails.
const spaceExceptions = new Set([
  "features/settings/SettingsScreen.module.css: padding: var(--space-3) var(--space-2) var(--space-5) 28px",
  "features/preferences/UpdaterSection.module.css: margin-top: 0.2em",
  "features/tasks/TaskRow.module.css: padding: 1px var(--space-3)",
  "features/tasks/TaskRow.module.css: padding: 1px var(--space-1)",
  "features/inbox/Sorting.module.css: padding: 1px var(--space-3)",
  "features/shell/Rail.module.css: padding: 1px var(--space-3)",
  "features/shell/ProjectMenu.module.css: padding: 1px var(--space-3)",
  "features/labels/LabelRow.module.css: padding: var(--space-4) 0 0 40px",
  "features/agent/Attachments.module.css: padding: 1px var(--space-1)",
  "features/agent/CodeView.module.css: padding: 0 var(--space-4) 0 18px",
  "features/task-detail/Markdown.module.css: padding-left: 1.5em",
  "features/task-detail/Markdown.module.css: padding-left: 2em",
  "features/task-detail/TaskDetail.module.css: margin-bottom: -1px",
  "features/task-detail/AttachmentList.module.css: padding: 1px var(--space-1)",
  "features/refine-analysis/RefineAnalysisScreen.module.css: margin-top: 20px",
  "features/branches/MergeReviewLink.module.css: padding: 0 0.4em",
  "components/ShortcutOverlay.module.css: padding: 1px var(--space-3)",
]);

// Heading sizes in the Markdown editor and its glyphs stay relative to the
// text around them, so they are not tokens.
const fontSizeExceptions = new Set([
  "features/markdown-editor/MarkdownEditor.module.css: font-size: 1.6em",
  "features/markdown-editor/MarkdownEditor.module.css: font-size: 1.4em",
  "features/markdown-editor/MarkdownEditor.module.css: font-size: 1.2em",
]);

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
      else if (
        spaceProp.test(prop) &&
        hasLiteralLength(value) &&
        !spaceExceptions.has(`${file}: ${prop}: ${value.trim()}`)
      )
        add("space", file, css, at, text);
      else if (
        prop === "font-size" &&
        hasLiteralLength(value) &&
        !fontSizeExceptions.has(`${file}: ${prop}: ${value.trim()}`)
      )
        add("fontSize", file, css, at, text);
      else if (prop === "font-weight" && /^\s*\d+\s*$/.test(value))
        add("fontWeight", file, css, at, text);
      else if (
        prop === "box-shadow" &&
        !/^\s*(none|inherit|initial|unset)\s*$/.test(value) &&
        !/^\s*var\(/.test(value) &&
        // inset shadows are state marks (selection edge, focus ring), not elevation.
        !/^\s*inset\b/.test(value)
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
