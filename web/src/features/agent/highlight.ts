import type { HLJSApi, LanguageFn } from "highlight.js";

// Each language is its own dynamic import, so highlight.js and a grammar are
// fetched only when a file or a fenced block of that language is shown, and
// the entry bundle (make web-size) does not grow.
const loaders: Record<string, () => Promise<{ default: LanguageFn }>> = {
  bash: () => import("highlight.js/lib/languages/bash"),
  c: () => import("highlight.js/lib/languages/c"),
  cpp: () => import("highlight.js/lib/languages/cpp"),
  css: () => import("highlight.js/lib/languages/css"),
  diff: () => import("highlight.js/lib/languages/diff"),
  dockerfile: () => import("highlight.js/lib/languages/dockerfile"),
  go: () => import("highlight.js/lib/languages/go"),
  ini: () => import("highlight.js/lib/languages/ini"),
  java: () => import("highlight.js/lib/languages/java"),
  javascript: () => import("highlight.js/lib/languages/javascript"),
  json: () => import("highlight.js/lib/languages/json"),
  kotlin: () => import("highlight.js/lib/languages/kotlin"),
  makefile: () => import("highlight.js/lib/languages/makefile"),
  markdown: () => import("highlight.js/lib/languages/markdown"),
  python: () => import("highlight.js/lib/languages/python"),
  ruby: () => import("highlight.js/lib/languages/ruby"),
  rust: () => import("highlight.js/lib/languages/rust"),
  sql: () => import("highlight.js/lib/languages/sql"),
  swift: () => import("highlight.js/lib/languages/swift"),
  typescript: () => import("highlight.js/lib/languages/typescript"),
  xml: () => import("highlight.js/lib/languages/xml"),
  yaml: () => import("highlight.js/lib/languages/yaml"),
};

// Names used in fences and file extensions that map to a grammar above.
const aliases: Record<string, string> = {
  sh: "bash",
  shell: "bash",
  zsh: "bash",
  golang: "go",
  mod: "go",
  js: "javascript",
  jsx: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  ts: "typescript",
  tsx: "typescript",
  py: "python",
  rb: "ruby",
  rs: "rust",
  yml: "yaml",
  toml: "ini",
  html: "xml",
  htm: "xml",
  svg: "xml",
  plist: "xml",
  tmpl: "xml",
  h: "c",
  cc: "cpp",
  hpp: "cpp",
  kt: "kotlin",
  mk: "makefile",
  md: "markdown",
  patch: "diff",
};

// The grammar for a fence language or a file path, or undefined when there is
// none (the text is then shown as it is).
export function languageFor(nameOrPath: string): string | undefined {
  const base = nameOrPath.split("/").at(-1)?.toLowerCase() ?? "";
  if (base === "makefile") return "makefile";
  if (base === "dockerfile") return "dockerfile";
  const dot = base.lastIndexOf(".");
  const key = dot > 0 ? base.slice(dot + 1) : dot < 0 ? base : "";
  const name = aliases[key] ?? key;
  return name in loaders ? name : undefined;
}

let core: Promise<HLJSApi> | undefined;
const registered = new Map<string, Promise<void>>();

function load(lang: string): Promise<HLJSApi> {
  core ??= import("highlight.js/lib/core").then((m) => m.default);
  return core.then(async (hljs) => {
    let ready = registered.get(lang);
    if (!ready) {
      ready = loaders[lang]!().then((m) => hljs.registerLanguage(lang, m.default));
      registered.set(lang, ready);
    }
    await ready;
    return hljs;
  });
}

// Highlight code and return one HTML string per line, or null when there is no
// grammar or highlighting fails. A token such as a block comment can span
// lines, so the open spans are closed at each line end and reopened on the
// next, which lets a diff view color a line on its own.
export async function highlightLines(code: string, lang: string): Promise<string[] | null> {
  if (!(lang in loaders)) return null;
  try {
    const hljs = await load(lang);
    const html = hljs.highlight(code, { language: lang, ignoreIllegals: true }).value;
    return splitLines(html);
  } catch {
    return null;
  }
}

export function splitLines(html: string): string[] {
  const lines: string[] = [];
  const open: string[] = [];
  let cur = "";
  for (const part of html.split(/(<\/?span[^>]*>)/)) {
    if (part.startsWith("</span")) {
      open.pop();
      cur += part;
    } else if (part.startsWith("<span")) {
      open.push(part);
      cur += part;
    } else {
      const pieces = part.split("\n");
      pieces.forEach((piece, i) => {
        if (i > 0) {
          lines.push(cur + "</span>".repeat(open.length));
          cur = open.join("");
        }
        cur += piece;
      });
    }
  }
  lines.push(cur);
  return lines;
}
