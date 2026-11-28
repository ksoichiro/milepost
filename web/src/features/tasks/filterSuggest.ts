// Completion for the Tasks filter box. The keys and fixed values mirror the
// filter language of internal/query/query.go.

export const filterKeys = [
  "project",
  "status",
  "category",
  "type",
  "priority",
  "milestone",
  "parent",
  "label",
  "pr",
  "branch",
  "open",
  "blocked",
] as const;

// Names of the current project, offered after their key.
export type FilterLookups = {
  labels: string[];
  statuses: string[];
  types: string[];
  milestones: string[];
};

export const noFilterLookups: FilterLookups = {
  labels: [],
  statuses: [],
  types: [],
  milestones: [],
};

const fixedValues: Record<string, string[]> = {
  priority: ["P0", "P1", "P2", "P3"],
  category: ["backlog", "todo", "in_progress", "waiting", "done", "canceled"],
  open: ["true", "false", "all"],
  blocked: ["true", "false"],
};

export type Suggestion = {
  kind: "key" | "value";
  // What the list shows: a key with its colon, or a value.
  label: string;
  // The token that replaces the one being typed.
  token: string;
};

export type Suggestions = {
  // The span of the draft the chosen token replaces.
  from: number;
  to: number;
  items: Suggestion[];
};

// The span of the token that contains the caret. A space inside double quotes
// belongs to the token, as in the query parser.
function tokenAt(text: string, caret: number): { from: number; to: number } {
  let start = 0;
  let inQuote = false;
  let i = 0;
  for (; i < text.length; i++) {
    const c = text[i] ?? "";
    if (c === '"') inQuote = !inQuote;
    else if (!inQuote && /\s/.test(c)) {
      if (i >= caret) break;
      start = i + 1;
    }
  }
  return { from: start, to: i };
}

// A value with a space (or a quote) has to be quoted for the parser. A name
// with a double quote cannot be written in the filter language at all.
function valueToken(prefix: string, value: string): string | null {
  if (value.includes('"')) return null;
  return /\s/.test(value) ? `${prefix}"${value}"` : `${prefix}${value}`;
}

function valuesFor(key: string, lookups: FilterLookups): string[] {
  switch (key) {
    case "label":
      return lookups.labels;
    case "status":
      return lookups.statuses;
    case "type":
      return lookups.types;
    case "milestone":
      return lookups.milestones;
    default:
      return fixedValues[key] ?? [];
  }
}

// suggest returns the candidates for the token under the caret, or null when
// there is nothing to offer: no key typed yet, no value list for the key, or
// the token already is the only candidate.
export function suggest(text: string, caret: number, lookups: FilterLookups): Suggestions | null {
  const { from, to } = tokenAt(text, caret);
  const typed = text.slice(from, Math.max(from, Math.min(caret, to)));
  const negation = typed.startsWith("-") ? "-" : "";
  const body = typed.slice(negation.length);
  const colon = body.indexOf(":");
  let items: Suggestion[];

  if (colon === -1) {
    if (body === "" || body.includes('"')) return null;
    const lower = body.toLowerCase();
    items = filterKeys
      .filter((key) => key.startsWith(lower))
      .map((key) => ({ kind: "key" as const, label: `${key}:`, token: `${negation}${key}:` }));
  } else {
    const key = body.slice(0, colon);
    const rest = body.slice(colon + 1).replace(/^"/, "");
    const lower = rest.toLowerCase();
    items = [];
    for (const value of valuesFor(key, lookups)) {
      if (!value.toLowerCase().includes(lower)) continue;
      const token = valueToken(`${negation}${key}:`, value);
      if (token !== null) items.push({ kind: "value", label: value, token });
    }
  }

  const current = text.slice(from, to);
  if (items.length === 0 || (items.length === 1 && items[0]?.token === current)) return null;
  return { from, to, items };
}

// apply replaces the token under the caret with the chosen one. A value is
// followed by a space so the next token can start; a key is not, because its
// value comes next.
export function applySuggestion(
  text: string,
  { from, to }: Suggestions,
  item: Suggestion,
): { text: string; caret: number } {
  const tail = text.slice(to);
  const isKey = item.kind === "key";
  const gap = isKey || tail.startsWith(" ") ? "" : " ";
  const next = text.slice(0, from) + item.token + gap + tail;
  // The caret ends after the space that follows a value, whether it was
  // already there or just added.
  return { text: next, caret: from + item.token.length + (isKey ? 0 : 1) };
}
