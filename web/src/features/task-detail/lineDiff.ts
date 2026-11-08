export type DiffLine = { kind: "same" | "add" | "del"; text: string };

// Past this many line pairs the LCS table gets too big for a render, so the
// whole old text shows as removed and the whole new text as added.
const MAX_CELLS = 1_000_000;

function lines(text: string | null): string[] {
  return text ? text.split("\n") : [];
}

// A line-based diff through the longest common subsequence. Task bodies are
// short Markdown, so this beats pulling in a diff library for the entry bundle.
export function lineDiff(oldText: string | null, newText: string | null): DiffLine[] {
  const a = lines(oldText);
  const b = lines(newText);
  if (a.length * b.length > MAX_CELLS) {
    return [
      ...a.map((text) => ({ kind: "del" as const, text })),
      ...b.map((text) => ({ kind: "add" as const, text })),
    ];
  }
  // lcs[i * w + j] is the common subsequence length of a[i..] and b[j..].
  const w = b.length + 1;
  const lcs = new Uint32Array((a.length + 1) * w);
  const at = (i: number, j: number) => lcs[i * w + j] ?? 0;
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lcs[i * w + j] = a[i] === b[j] ? at(i + 1, j + 1) + 1 : Math.max(at(i + 1, j), at(i, j + 1));
    }
  }
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    const x = a[i] ?? "";
    const y = b[j] ?? "";
    if (x === y) {
      out.push({ kind: "same", text: x });
      i++;
      j++;
    } else if (at(i + 1, j) >= at(i, j + 1)) {
      out.push({ kind: "del", text: x });
      i++;
    } else {
      out.push({ kind: "add", text: y });
      j++;
    }
  }
  for (; i < a.length; i++) out.push({ kind: "del", text: a[i] ?? "" });
  for (; j < b.length; j++) out.push({ kind: "add", text: b[j] ?? "" });
  return out;
}
