export type Segment = { text: string; hit: boolean };

const start = "\u0002";
const end = "\u0003";

// The server marks matches with control characters rather than markup, so a
// title like "[WIP] <b>" can never be mistaken for a highlight. A start with
// no end marks the rest of the text as a hit.
export function splitHighlights(snippet: string): Segment[] {
  const out: Segment[] = [];
  let hit = false;
  let text = "";
  for (const char of snippet) {
    if (char === start || char === end) {
      if (text !== "") out.push({ text, hit });
      text = "";
      hit = char === start;
    } else {
      text += char;
    }
  }
  if (text !== "") out.push({ text, hit });
  return out;
}
