// Only the path is needed, so the tree can list files that did not change too.
export type TreeFile = { path: string };

export type TreeNode<T extends TreeFile> =
  | { kind: "dir"; name: string; path: string; children: TreeNode<T>[] }
  | { kind: "file"; name: string; path: string; file: T };

type Dir<T> = { dirs: Map<string, Dir<T>>; files: { name: string; file: T }[] };

function byName(a: { name: string }, b: { name: string }): number {
  return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
}

// Directories come before files, both by name. A directory that holds nothing
// but one directory is joined with it, so a deep path takes one row.
export function buildTree<T extends TreeFile>(files: T[]): TreeNode<T>[] {
  const root: Dir<T> = { dirs: new Map(), files: [] };
  for (const file of files) {
    const parts = file.path.split("/");
    const name = parts.pop() ?? "";
    let dir = root;
    for (const part of parts) {
      let next = dir.dirs.get(part);
      if (next === undefined) {
        next = { dirs: new Map(), files: [] };
        dir.dirs.set(part, next);
      }
      dir = next;
    }
    dir.files.push({ name, file });
  }
  return nodes(root, "");
}

function nodes<T extends TreeFile>(dir: Dir<T>, prefix: string): TreeNode<T>[] {
  const dirs = [...dir.dirs].map(([first, start]) => {
    let name = first;
    let inner = start;
    while (inner.files.length === 0 && inner.dirs.size === 1) {
      const [only] = inner.dirs;
      if (only === undefined) break;
      name += `/${only[0]}`;
      inner = only[1];
    }
    const path = prefix + name;
    return { kind: "dir" as const, name, path, children: nodes(inner, `${path}/`) };
  });
  const files = dir.files.map(({ name, file }) => ({
    kind: "file" as const,
    name,
    path: file.path,
    file,
  }));
  return [...dirs.sort(byName), ...files.sort(byName)];
}

// The files from the top of the tree to the bottom, so the diffs beside it
// come in the same order.
export function readingOrder<T extends TreeFile>(tree: TreeNode<T>[]): T[] {
  return tree.flatMap((node) => (node.kind === "file" ? [node.file] : readingOrder(node.children)));
}

export function filterFiles<T extends TreeFile>(files: T[], text: string): T[] {
  const needle = text.trim().toLowerCase();
  return files.filter((file) => file.path.toLowerCase().includes(needle));
}
