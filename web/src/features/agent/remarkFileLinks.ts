import { pathPattern, worktreeFilePath } from "./filePaths";

// Node shapes are declared here because mdast types are not a direct
// dependency.
type MdNode = { type: string; value?: string; url?: string; children?: MdNode[] };

// Links and code are left alone: a link already has a target, and inline code
// is handled by the code component (a fenced block must stay plain text).
const skipped = new Set(["link", "linkReference", "code", "inlineCode", "definition"]);

export const fileLinkScheme = "milepost-file:";

function split(value: string, worktree: string): MdNode[] | undefined {
  const out: MdNode[] = [];
  let last = 0;
  for (const match of value.matchAll(pathPattern)) {
    const path = worktreeFilePath(match[0], worktree);
    if (path === undefined) continue;
    if (match.index > last) out.push({ type: "text", value: value.slice(last, match.index) });
    out.push({
      type: "link",
      url: `${fileLinkScheme}${encodeURIComponent(path)}`,
      children: [{ type: "text", value: match[0] }],
    });
    last = match.index + match[0].length;
  }
  if (out.length === 0) return undefined;
  if (last < value.length) out.push({ type: "text", value: value.slice(last) });
  return out;
}

function walk(node: MdNode, worktree: string) {
  if (!node.children || skipped.has(node.type)) return;
  const next: MdNode[] = [];
  for (const child of node.children) {
    const parts = child.type === "text" && child.value ? split(child.value, worktree) : undefined;
    if (parts) next.push(...parts);
    else {
      walk(child, worktree);
      next.push(child);
    }
  }
  node.children = next;
}

// Turns a path named in the text into a link the viewer opens (see
// AgentMarkdown). Only paths inside the worktree become links.
export function remarkFileLinks({ worktree }: { worktree: string }) {
  return (tree: MdNode) => walk(tree, worktree);
}
