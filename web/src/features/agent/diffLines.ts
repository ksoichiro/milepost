export type DiffRow = { kind: "context" | "add" | "del"; text: string };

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
