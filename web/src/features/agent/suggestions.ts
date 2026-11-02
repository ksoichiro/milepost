import type { TimelineItem } from "./timeline";

export type SuggestionOption = { number: number; label: string };
export type SuggestionTopic = { heading?: string; options: SuggestionOption[] };

// Thresholds are starting points: longer items or lists are usually a report,
// not options the owner is asked to pick from.
const searchTail = 1500;
const maxLabel = 120;
const maxItems = 6;

const circled = "①②③④⑤⑥⑦⑧⑨⑩⑪⑫⑬⑭⑮⑯⑰⑱⑲⑳";
// Whitespace is required after "." and ")" so "1.5 seconds" is not an item.
const itemRe = /^(\s*)(?:(\d{1,2})(?:[.)]\s+|、\s*)|([①-⑳])\s*)(.*)$/;
// A question mark or "please" alone does not make a list the thing to choose
// from ("PR を作成しますか？" after a list of results is not about the items),
// so the text must name a choice. "どれも" / "どちらも" ("both are up to you")
// states a fact and is not a choice.
const choiceRe =
  /どれ(?!も)|どちら(?!も)|どの|いずれ|選|番号|どうし|どう進|\b(?:which|choose|pick|prefer|options?)\b/i;

type Run = {
  items: { number: number; label: string }[];
  first: number;
  last: number;
  // Numbering that does not start at 1 or skips a number: not options.
  broken: boolean;
};

const fenceRe = /^\s*```/;

// Only the part after the last level 1 or 2 heading is searched, so numbered
// results earlier in a long report are not taken for options.
function searchedLines(text: string): string[] {
  let lines = text.split("\n");
  let heading = -1;
  let fenced = false;
  lines.forEach((line, i) => {
    if (fenceRe.test(line)) fenced = !fenced;
    else if (!fenced && /^#{1,2}\s/.test(line)) heading = i;
  });
  if (heading >= 0) return lines.slice(heading + 1);
  if (text.length > searchTail) {
    lines = text.slice(-searchTail).split("\n");
    // The first line is probably cut in the middle.
    lines.shift();
  }
  return lines;
}

// An item often reads "**Name (recommended)**: a long description". The name
// is the label; a short parenthetical right after it is kept.
function itemLabel(raw: string): string {
  const m = /^\s*\*\*(.+?)\*\*(\s*[(（][^)）]*[)）])?/.exec(raw);
  return cleanLabel(m === null ? raw : `${m[1] ?? ""}${m[2] ?? ""}`);
}

function cleanLabel(s: string): string {
  return s
    .replace(/\*\*|__|`/g, "")
    .replace(/\*([^*]+)\*/g, "$1")
    .replace(/(^|\W)_([^_]+)_(?!\w)/g, "$1$2")
    .trim();
}

function cleanHeading(s: string): string {
  return s
    .replace(/^\s*#+\s*/, "")
    .replace(/\*\*|__|`/g, "")
    .replace(/[:：]\s*$/, "")
    .trim();
}

// Consecutive numbered items starting from 1. A line that continues an item
// (indented or a bullet, blank lines included) belongs to it. A run that
// breaks the numbering or starts elsewhere is kept, marked broken, so the
// caller can refuse the whole message instead of offering part of a list.
function findRuns(lines: string[]): Run[] {
  const runs: Run[] = [];
  let run: Run | undefined;
  let baseIndent = 0;
  let fenced = false;
  const close = () => {
    if (run !== undefined) runs.push(run);
    run = undefined;
  };
  lines.forEach((line, i) => {
    if (fenceRe.test(line)) {
      fenced = !fenced;
      close();
      return;
    }
    if (fenced) return;
    const m = itemRe.exec(line);
    if (m !== null && (run === undefined || (m[1] ?? "").length <= baseIndent)) {
      const number = m[2] !== undefined ? Number(m[2]) : circled.indexOf(m[3] ?? "") + 1;
      const label = m[4] ?? "";
      if (run !== undefined && number !== 1) {
        if (number !== run.items.length + 1) run.broken = true;
        run.items.push({ number, label: itemLabel(label) });
        run.last = i;
        return;
      }
      close();
      run = {
        items: [{ number, label: itemLabel(label) }],
        first: i,
        last: i,
        broken: number !== 1,
      };
      baseIndent = (m[1] ?? "").length;
      return;
    }
    if (run === undefined || line.trim() === "") return;
    if (/^\s+\S/.test(line) || /^\s*[-*+]\s/.test(line)) {
      run.last = i;
      return;
    }
    close();
  });
  close();
  return runs;
}

// The closest non-list line above the run, without Markdown markers.
function headingAbove(lines: string[], from: number, before: number): string | undefined {
  for (let i = before - 1; i >= from; i--) {
    const line = lines[i] ?? "";
    if (line.trim() !== "") return cleanHeading(line) || undefined;
  }
  return undefined;
}

export function extractSuggestions(text: string): SuggestionTopic[] {
  const lines = searchedLines(text);
  // A single "1." is not a list. Any other run that is not clean makes the
  // whole message a report, not a set of options.
  const found = findRuns(lines).filter((r) => r.broken || r.items.length >= 2);
  const clean = (r: Run) =>
    !r.broken &&
    r.items.length <= maxItems &&
    // A list of questions is not options.
    r.items.every(
      (it) => it.label !== "" && it.label.length <= maxLabel && !/[？?]$/.test(it.label),
    );
  if (!found.every(clean)) return [];
  const runs = found;
  if (runs.length === 0) return [];

  // The message must also ask to choose: the intro above the first list or the
  // first paragraph after the last list names a choice.
  const firstRun = runs[0];
  const lastRun = runs[runs.length - 1];
  if (firstRun === undefined || lastRun === undefined) return [];
  let from = lastRun.last + 1;
  while (from < lines.length && (lines[from] ?? "").trim() === "") from++;
  let to = from;
  while (to < lines.length && (lines[to] ?? "").trim() !== "") to++;
  const after = lines.slice(from, to).join("\n");
  // The intro is usually separated from the list by a blank line, so skip
  // blanks upward first, then take the paragraph there.
  let end = firstRun.first;
  while (end > 0 && (lines[end - 1] ?? "").trim() === "") end--;
  let start = end;
  while (start > 0 && (lines[start - 1] ?? "").trim() !== "") start--;
  const before = lines.slice(start, end).join("\n");
  if (!choiceRe.test(after) && !choiceRe.test(before)) return [];

  return runs.map((r, i) => {
    const heading = headingAbove(lines, i === 0 ? 0 : (runs[i - 1]?.last ?? -1) + 1, r.first);
    return heading === undefined ? { options: r.items } : { heading, options: r.items };
  });
}

type SuggestionSource = { resultSeq: number; text: string };

function hasPendingCard(items: TimelineItem[]): boolean {
  return items.some(
    (it) =>
      (it.kind === "card" && it.pending) || (it.kind === "tool" && hasPendingCard(it.children)),
  );
}

function asksWithQuestion(items: TimelineItem[]): boolean {
  return items.some(
    (it) =>
      ((it.kind === "card" || it.kind === "tool") &&
        (it.kind === "card" ? it.toolName : it.name) === "AskUserQuestion") ||
      (it.kind === "tool" && asksWithQuestion(it.children)),
  );
}

// The assistant text the buttons are made from, only while the session waits
// for the owner and the newest item is a turn that ended without an error.
export function suggestionSource(
  items: TimelineItem[],
  sessionState: string,
): SuggestionSource | undefined {
  if (sessionState !== "idle") return undefined;
  const last = items[items.length - 1];
  if (last === undefined || last.kind !== "turn" || last.error !== undefined) return undefined;
  if (hasPendingCard(items)) return undefined;

  let from = items.length - 1;
  while (from > 0 && items[from - 1]?.kind !== "turn") from--;
  const segment = items.slice(from, items.length - 1);
  if (asksWithQuestion(segment)) return undefined;

  for (let i = segment.length - 1; i >= 0; i--) {
    const it = segment[i];
    if (it?.kind === "text") return { resultSeq: last.seq, text: it.text };
  }
  return undefined;
}

export function replyText(topics: SuggestionTopic[], picks: (number | undefined)[]): string {
  const lines: string[] = [];
  topics.forEach((topic, i) => {
    const option = topic.options.find((o) => o.number === picks[i]);
    if (option === undefined) return;
    const line = `${option.number}. ${option.label}`;
    // A single topic is sent bare, since its heading is the question itself.
    lines.push(topics.length > 1 && topic.heading ? `${topic.heading}: ${line}` : line);
  });
  return lines.join("\n");
}
