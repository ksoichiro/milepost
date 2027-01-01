import { fromMarkdown } from "mdast-util-from-markdown";
import { remarkOriginalFold } from "../task-detail/remarkOriginalFold";

// A blank refine left in a body: the label to show and where its marker sits.
// duringWork marks a question that only a result of the work can answer, so it
// does not have to be answered before the work starts.
export type Blank = { label: string; start: number; end: number; duringWork: boolean };

// The texts before the colon that mark a question to ask during the work. They
// are fixed, not translated like "TBD": a prefix that is not listed here is an
// open question. Keep in step with internal/refine/blanks.go.
const duringWorkPrefixes = ["ask during work", "実行中に確認"];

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
// The prefix never contains code, so a colon inside a code span is content.
function parseInner(inner: string): { label: string; duringWork: boolean } {
  const tick = inner.indexOf("`");
  const colon = (tick === -1 ? inner : inner.slice(0, tick)).search(/[:：]/);
  if (colon === -1) return { label: inner.trim(), duringWork: false };
  return {
    label: inner.slice(colon + 1).trim(),
    duringWork: duringWorkPrefixes.includes(inner.slice(0, colon).trim().toLowerCase()),
  };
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
      const children = node.children ?? [];
      const first = children[0];
      const last = children[children.length - 1];
      const start = node.position?.start.offset;
      const end = node.position?.end.offset;
      // The label is cut from the source rather than joined from text
      // nodes, so inline code and other Markdown inside it are kept when
      // the answer is written back.
      const from = first?.position?.start.offset;
      const to = last?.position?.end.offset;
      if (
        first?.type === "text" &&
        last?.type === "text" &&
        first.value?.startsWith("[") &&
        last.value?.endsWith("]") &&
        start !== undefined &&
        end !== undefined &&
        from !== undefined &&
        to !== undefined
      ) {
        const { label, duringWork } = parseInner(body.slice(from + 1, to - 1));
        if (label !== "") blanks.push({ label, start, end, duringWork });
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

export type LabelPart = { code: boolean; text: string };

// Splits a label into plain text and code spans so the list can show code
// as code. A span opens and closes with the same number of backticks, as
// in CommonMark.
export function labelParts(label: string): LabelPart[] {
  const parts: LabelPart[] = [];
  const span = /(`+)([\s\S]*?[^`])\1(?!`)/g;
  let rest = 0;
  for (const match of label.matchAll(span)) {
    if (match.index > rest) parts.push({ code: false, text: label.slice(rest, match.index) });
    parts.push({ code: true, text: match[2] ?? "" });
    rest = match.index + match[0].length;
  }
  if (rest < label.length) parts.push({ code: false, text: label.slice(rest) });
  return parts;
}

// The mark refine puts right after the recommended option in a choice
// question (refine design 4.4), in either bracket width. The answer follows
// the mark's language so the body stays in one language.
const recommendedMark = /[(（](推奨|recommended)(?:[\s。、,.：:;；][^()（）]*)?[)）]/i;

// The fixed answer for the Accept button, or null when the label names no
// recommendation. Extracting the option's name instead would mean guessing
// where it starts in a Japanese sentence.
export function recommendedAnswer(label: string): string | null {
  const match = recommendedMark.exec(label);
  if (!match) return null;
  return match[1] === "推奨" ? "推奨案で" : "As recommended";
}
