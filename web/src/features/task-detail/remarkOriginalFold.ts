// Node shapes are declared here because mdast types are not a direct
// dependency.
type MdNode = {
  type: string;
  value?: string;
  children?: MdNode[];
  data?: { hName?: string };
};

const opener = "<details>\n<summary>Original text</summary>";
const closer = "</details>";

function isHtml(node: MdNode, value: string): boolean {
  return node.type === "html" && node.value?.trim() === value;
}

function fold(children: MdNode[]): MdNode {
  return {
    type: "originalTextFold",
    data: { hName: "details" },
    children: [
      {
        type: "originalTextSummary",
        data: { hName: "summary" },
        children: [{ type: "text", value: "Original text" }],
      },
      ...children,
    ],
  };
}

// The server stores the original body of a refined task in a <details> block.
// Raw HTML stays off, so exactly that block is recognized and turned into a
// real fold. Folds nest because an applied task can be refined again.
export function remarkOriginalFold() {
  return (tree: MdNode) => {
    const root = tree.children;
    if (!root) return;
    const stack: MdNode[][] = [[]];
    const open = (): MdNode[] => stack[stack.length - 1] ?? [];
    for (const node of root) {
      if (isHtml(node, opener)) {
        stack.push([]);
      } else if (stack.length > 1 && isHtml(node, closer)) {
        const inner = stack.pop() ?? [];
        open().push(fold(inner));
      } else {
        open().push(node);
      }
    }
    // An unclosed opener means the text is not what the server wrote.
    if (stack.length === 1) tree.children = open();
  };
}
