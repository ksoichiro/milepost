// Extensions that make a bare name such as "Makefile.go" or "go.mod" read as a
// file. A name with a directory part needs no such help.
const knownExtensions = new Set([
  "md",
  "go",
  "ts",
  "tsx",
  "js",
  "jsx",
  "css",
  "html",
  "json",
  "yml",
  "yaml",
  "toml",
  "sql",
  "txt",
  "sh",
  "py",
  "mod",
  "sum",
  "tmpl",
  "plist",
  "svg",
]);

// A path-like token inside text. The lookbehind keeps it out of URLs, e-mail
// addresses and the middle of a longer word; the lookahead leaves a sentence's
// closing dot out of the match.
export const pathPattern =
  /(?<![\w@:/.\\-])(?:\/|\.\/)?(?:[\w.-]+\/)*[\w.-]+\.[A-Za-z][A-Za-z0-9]{0,7}(?![\w-])/g;

// A path made relative to the worktree, or undefined when it does not name
// something inside it. Absolute paths are accepted only under the worktree,
// which is how the agent's tools report them.
export function worktreeRelative(text: string, worktree: string): string | undefined {
  let path = text.trim();
  if (path === "" || /\s/.test(path) || path.includes("://")) return undefined;
  const root = worktree.replace(/\/+$/, "");
  if (path.startsWith("/")) {
    if (root === "" || !path.startsWith(`${root}/`)) return undefined;
    path = path.slice(root.length + 1);
  } else if (path.startsWith("./")) {
    path = path.slice(2);
  }
  if (path === "" || path.endsWith("/") || path.split("/").some((part) => part === "..")) {
    return undefined;
  }
  return path;
}

// Like worktreeRelative, but only for text that reads as a file name, since
// prose also holds "e.g." and "v1.2". The server still checks every path; this
// only decides what is worth a link.
export function worktreeFilePath(text: string, worktree: string): string | undefined {
  const path = worktreeRelative(text, worktree);
  if (path === undefined) return undefined;
  const name = path.split("/").at(-1) ?? "";
  const dot = name.lastIndexOf(".");
  if (dot <= 0 && !path.includes("/")) return undefined;
  const ext = dot < 0 ? "" : name.slice(dot + 1).toLowerCase();
  if (!/^[a-z][a-z0-9]{0,7}$/.test(ext)) return undefined;
  if (!path.includes("/") && !knownExtensions.has(ext)) return undefined;
  return path;
}

export function isMarkdownPath(path: string): boolean {
  return /\.(md|markdown)$/i.test(path);
}
