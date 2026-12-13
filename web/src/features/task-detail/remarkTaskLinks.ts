// Node shapes are declared here because mdast types are not a direct
// dependency.
export type MdNode = { type: string; value?: string; url?: string; children?: MdNode[] };

// A link already has a target and a fenced block must stay plain text. Inline
// code is handled separately: agents often write an ID as `DEMO-12`.
const skipped = new Set(["link", "linkReference", "code", "inlineCode", "definition"]);

export const taskLinkScheme = "milepost-task:";

// Matches the display ID shape (model.displayIDRe) for one project prefix. A
// token glued to other letters or digits (UTF-8, XDEMO-1) is not an ID.
export function taskIdPattern(prefix: string): RegExp {
  const escaped = prefix.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return new RegExp(`(?<![A-Za-z0-9])${escaped}-\\d+(?![A-Za-z0-9])`, "g");
}

type UrlOf = (token: string) => string;

function link(url: string, child: MdNode): MdNode {
  return { type: "link", url, children: [child] };
}

function split(value: string, pattern: RegExp, urlOf: UrlOf): MdNode[] | undefined {
  const out: MdNode[] = [];
  let last = 0;
  for (const match of value.matchAll(pattern)) {
    if (match.index > last) out.push({ type: "text", value: value.slice(last, match.index) });
    out.push(link(urlOf(match[0]), { type: "text", value: match[0] }));
    last = match.index + match[0].length;
  }
  if (out.length === 0) return undefined;
  if (last < value.length) out.push({ type: "text", value: value.slice(last) });
  return out;
}

// Shared with remarkPrLinks: replaces every match of pattern in text and in
// whole-value inline code with a link to urlOf(match).
export function walk(node: MdNode, pattern: RegExp, urlOf: UrlOf) {
  if (!node.children || skipped.has(node.type)) return;
  const next: MdNode[] = [];
  for (const child of node.children) {
    if (child.type === "text" && child.value) {
      const parts = split(child.value, pattern, urlOf);
      if (parts) {
        next.push(...parts);
        continue;
      }
    } else if (child.type === "inlineCode" && child.value) {
      const whole = new RegExp(`^${pattern.source}$`);
      if (whole.test(child.value)) {
        next.push(link(urlOf(child.value), child));
        continue;
      }
    } else {
      walk(child, pattern, urlOf);
    }
    next.push(child);
  }
  node.children = next;
}

// Turns an ID of the current project named in the text into a link to the task.
// IDs of other projects are left as they are.
export function remarkTaskLinks({ prefix }: { prefix: string }) {
  const pattern = taskIdPattern(prefix);
  return (tree: MdNode) => walk(tree, pattern, (id) => `${taskLinkScheme}${id}`);
}
