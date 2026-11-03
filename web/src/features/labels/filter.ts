// Builds the `label:` term of the filter language. The language has no escape
// for a quote, so a name is quoted whenever it holds anything the tokenizer
// would split on or read as a key.
export function labelTerm(name: string): string {
  return /[\s:"]/.test(name) ? `label:"${name}"` : `label:${name}`;
}

// A token is a run of non-space characters in which a double quote opens a
// span that may contain spaces, the way the server splits the query.
const token = /(?:[^\s"]|"[^"]*"?)+/g;

// Puts the label into a list search: earlier (non-negated) label terms are
// replaced, everything else is kept.
export function withLabelFilter(q: unknown, name: string): string {
  const kept = (typeof q === "string" ? (q.match(token) ?? []) : []).filter(
    (part) => !part.toLowerCase().startsWith("label:"),
  );
  return [...kept, labelTerm(name)].join(" ");
}
