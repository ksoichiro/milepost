import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

const srcDir = join(__dirname, "..");

function cssFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name);
    if (e.isDirectory()) return cssFiles(path);
    return e.name.endsWith(".css") ? [path] : [];
  });
}

const sheets: Record<string, string> = Object.fromEntries(
  cssFiles(srcDir).map((f) => [f.slice(srcDir.length + 1), readFileSync(f, "utf8")]),
);

// Set at run time through a style attribute, or owned by a library.
const runtimeOrLibrary = [
  /^--detail-width$/,
  /^--label-color$/,
  /^--md-indent$/,
  /^--md-hang$/,
  /^--radix-/,
];

test("everyCssVariableUsedIsDefined", () => {
  const defined = new Set<string>();
  for (const css of Object.values(sheets)) {
    for (const m of css.matchAll(/(--[\w-]+)\s*:/g)) defined.add(m[1] ?? "");
  }

  const undefinedUses: string[] = [];
  for (const [file, css] of Object.entries(sheets)) {
    for (const m of css.matchAll(/var\(\s*(--[\w-]+)/g)) {
      const name = m[1] ?? "";
      if (defined.has(name) || runtimeOrLibrary.some((re) => re.test(name))) continue;
      undefinedUses.push(`${file}: ${name}`);
    }
  }

  expect(undefinedUses).toEqual([]);
});
