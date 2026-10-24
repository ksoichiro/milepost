// A key strictly between two others in plain code unit order, which is how the
// server compares ranks. Used only to place a task optimistically: the server
// assigns the real rank and the response replaces this one.
const minChar = 0x20;
const maxChar = 0x7e;

export function rankBetween(lo: string, hi: string | null): string {
  let out = "";
  let bounded = hi !== null;
  for (let i = 0; ; i++) {
    const a = i < lo.length ? lo.charCodeAt(i) : minChar - 1;
    let b = maxChar + 1;
    if (bounded && hi !== null) {
      // lo >= hi; nothing fits between them, so settle for just above lo.
      if (i >= hi.length) return `${lo}${String.fromCharCode(minChar)}`;
      b = hi.charCodeAt(i);
    }
    if (b - a > 1) return out + String.fromCharCode(a + ((b - a) >> 1));
    out += String.fromCharCode(Math.max(a, minChar));
    if (b > a) bounded = false;
  }
}
