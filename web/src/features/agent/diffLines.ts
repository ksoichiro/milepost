export type DiffRow = { kind: "context" | "add" | "del"; text: string };

// One column, or the old file beside the new one.
export type DiffLayout = "unified" | "split";

// Rows of a unified patch that was made with the whole file as context: one
// hunk that starts at line 1, so context and added lines read as the new file
// and context and deleted lines as the old one. The header is skipped.
export function parseDiff(diff: string): DiffRow[] {
  const rows: DiffRow[] = [];
  let inHunk = false;
  const lines = diff.split("\n");
  if (lines.at(-1) === "") lines.pop();
  for (const line of lines) {
    if (!inHunk) {
      inHunk = line.startsWith("@@");
      continue;
    }
    // A later hunk header (a file with a very long run of context is split).
    if (line.startsWith("@@")) continue;
    if (line.startsWith("\\")) continue; // "\ No newline at end of file"
    const mark = line[0];
    const text = line.slice(1);
    if (mark === "+") rows.push({ kind: "add", text });
    else if (mark === "-") rows.push({ kind: "del", text });
    else rows.push({ kind: "context", text });
  }
  return rows;
}

// Rows for a file that is new to the session: every line is added.
export function allAdded(content: string): DiffRow[] {
  const lines = content.split("\n");
  if (lines.at(-1) === "") lines.pop();
  return lines.map((text) => ({ kind: "add", text }));
}

// Rows for a file that did not change: every line is context.
export function plainRows(content: string): DiffRow[] {
  return allAdded(content).map((r) => ({ ...r, kind: "context" }));
}

// Text of the old and of the new side, for highlighting each as one piece.
export function sides(rows: DiffRow[]): { oldText: string; newText: string } {
  const join = (keep: DiffRow["kind"]) =>
    rows
      .filter((r) => r.kind === "context" || r.kind === keep)
      .map((r) => r.text)
      .join("\n");
  return { oldText: join("del"), newText: join("add") };
}

// A row with its line number on each side, null where that side has no such
// line.
export type NumberedRow = DiffRow & { old: number | null; new: number | null };

export function numberRows(rows: DiffRow[]): NumberedRow[] {
  let old = 0;
  let now = 0;
  return rows.map((row) => ({
    ...row,
    old: row.kind === "add" ? null : ++old,
    new: row.kind === "del" ? null : ++now,
  }));
}

// One line of a changed file. A deleted line is counted in the old file, every
// other line in the new one.
export type LineRef = { side: "old" | "new"; line: number; text: string };

export function lineRef(row: NumberedRow): LineRef {
  return row.new === null
    ? { side: "old", line: row.old ?? 0, text: row.text }
    : { side: "new", line: row.new, text: row.text };
}

// The text is part of it: a line that changed is another line, even when its
// number is the same.
export function lineId({ side, line, text }: LineRef): string {
  return `${side}:${line}:${text}`;
}

// Rows [from, to), shown or folded away.
export type Segment = { folded: boolean; from: number; to: number };

const contextLines = 3;
// Fewer lines than this stay: the button that replaces them takes one too.
const minFold = 4;

// Splits the rows into what is near a change and the unchanged runs between.
export function foldRows(rows: DiffRow[]): Segment[] {
  const out: Segment[] = [];
  let shownFrom = 0;
  let i = 0;
  while (i < rows.length) {
    if (rows[i]?.kind !== "context") {
      i++;
      continue;
    }
    const start = i;
    while (i < rows.length && rows[i]?.kind === "context") i++;
    const from = start === 0 ? 0 : start + contextLines;
    const to = i === rows.length ? i : i - contextLines;
    if (to - from < minFold) continue;
    if (from > shownFrom) out.push({ folded: false, from: shownFrom, to: from });
    out.push({ folded: true, from, to });
    shownFrom = to;
  }
  if (rows.length > shownFrom) out.push({ folded: false, from: shownFrom, to: rows.length });
  return out;
}

// The rows [from, to) side by side, as indexes of the old and the new side.
// Deleted lines stand next to the added lines that follow them.
export function pairRows(
  rows: DiffRow[],
  from: number,
  to: number,
): [old: number | null, now: number | null][] {
  const out: [number | null, number | null][] = [];
  let i = from;
  while (i < to) {
    if (rows[i]?.kind === "context") {
      out.push([i, i]);
      i++;
      continue;
    }
    const dels: number[] = [];
    const adds: number[] = [];
    while (i < to && rows[i]?.kind === "del") dels.push(i++);
    while (i < to && rows[i]?.kind === "add") adds.push(i++);
    for (let n = 0; n < Math.max(dels.length, adds.length); n++) {
      out.push([dels[n] ?? null, adds[n] ?? null]);
    }
  }
  return out;
}

// The side that alone has no newline at its end. Its last line then reads the
// same on both sides, which needs an explanation.
export function missingNewline(diff: string): "old" | "new" | null {
  const lines = diff.split("\n");
  const marks = lines.flatMap((line, i) => (line.startsWith("\\") ? [lines[i - 1]?.[0]] : []));
  if (marks.length !== 1 || marks[0] === " ") return null;
  return marks[0] === "-" ? "old" : "new";
}
