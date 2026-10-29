import { fromMarkdown } from "mdast-util-from-markdown";
import { remarkOriginalFold } from "../task-detail/remarkOriginalFold";

// A blank refine left in a body: the label to show and where its marker sits.
export type Blank = { label: string; start: number; end: number };

// Node shapes are declared here because mdast types are not a direct
// dependency.
type MdNode = {
  type: string;
  value?: string;
  children?: MdNode[];
  position?: { start: { offset?: number }; end: { offset?: number } };
};

// "TBD: version" and "要確認：バージョン" both label as the part after the
// colon, since the prefix is only the translated word for "to be decided".
function labelOf(inner: string): string {
  const colon = inner.search(/[:：]/);
  return (colon === -1 ? inner : inner.slice(colon + 1)).trim();
}

// Same rule as the proposal card: strong text in square brackets. Parsing
// the Markdown keeps markers quoted in code out, and the Original text fold
// is skipped because its blanks belong to an earlier proposal.
export function findBlanks(body: string): Blank[] {
  const tree = fromMarkdown(body) as MdNode;
  remarkOriginalFold()(tree);
  const blanks: Blank[] = [];
  const visit = (node: MdNode) => {
    if (node.type === "originalTextFold") return;
    if (node.type === "strong") {
      const text = (node.children ?? [])
        .map((child) => (child.type === "text" ? (child.value ?? "") : ""))
        .join("");
      const start = node.position?.start.offset;
      const end = node.position?.end.offset;
      if (text.startsWith("[") && text.endsWith("]") && start !== undefined && end !== undefined) {
        const label = labelOf(text.slice(1, -1));
        if (label !== "") blanks.push({ label, start, end });
      }
      return;
    }
    node.children?.forEach(visit);
  };
  visit(tree);
  return blanks;
}

// The marker becomes "**label:** answer", so the answered line still says
// what it answers and no longer counts as a blank.
export function answerBlank(body: string, blank: Blank, answer: string): string {
  const line = answer.replace(/\s+/g, " ").trim();
  return `${body.slice(0, blank.start)}**${blank.label}:** ${line}${body.slice(blank.end)}`;
}
