import { useSyncExternalStore } from "react";
import { storageKey } from "../../lib/base";
import { lineId, type LineRef } from "../agent/diffLines";

// A comment on one line of a file, not sent yet. The text of the line is kept
// with it: the agent may change the file before the comment is sent.
export type LineComment = LineRef & {
  path: string;
  // What was added. Empty while a new comment is being written.
  body: string;
  // The text in the open editor. Absent while the comment is not being edited.
  draft?: string;
};

export type CommentAnchor = Pick<LineComment, "path" | "side" | "line" | "text">;

export function isSameAnchor(a: CommentAnchor, b: CommentAnchor): boolean {
  return a.path === b.path && lineId(a) === lineId(b);
}

// What is sent for a comment. Text in an open editor counts, so nothing that
// was written is left behind.
export function writtenText(comment: LineComment): string {
  return comment.draft?.trim() || comment.body;
}

const none: LineComment[] = [];
const listeners = new Set<() => void>();
// The parsed value of each session, valid while the stored text is the same.
const parsed = new Map<string, { raw: string | null; comments: LineComment[] }>();
// Storage can be disabled (private mode) or full. The comments then last as
// long as the page does.
const unsaved = new Map<string, string>();

function key(sessionId: string): string {
  return storageKey(`milepost.lineComments.${sessionId}`);
}

function readRaw(sessionId: string): string | null {
  const kept = unsaved.get(sessionId);
  if (kept !== undefined) return kept;
  try {
    return localStorage.getItem(key(sessionId));
  } catch {
    return null;
  }
}

function isComment(value: unknown): value is LineComment {
  if (typeof value !== "object" || value === null) return false;
  const c = value as Record<string, unknown>;
  return (
    typeof c.path === "string" &&
    (c.side === "old" || c.side === "new") &&
    typeof c.line === "number" &&
    typeof c.text === "string" &&
    typeof c.body === "string" &&
    (c.draft === undefined || typeof c.draft === "string")
  );
}

function parse(raw: string | null): LineComment[] {
  if (raw === null) return none;
  try {
    const value: unknown = JSON.parse(raw);
    return Array.isArray(value) ? value.filter(isComment) : none;
  } catch {
    return none;
  }
}

export function readComments(sessionId: string): LineComment[] {
  const raw = readRaw(sessionId);
  const cached = parsed.get(sessionId);
  if (cached !== undefined && cached.raw === raw) return cached.comments;
  const comments = parse(raw);
  parsed.set(sessionId, { raw, comments });
  return comments;
}

function write(sessionId: string, comments: LineComment[]): void {
  const raw = comments.length === 0 ? null : JSON.stringify(comments);
  try {
    if (raw === null) localStorage.removeItem(key(sessionId));
    else localStorage.setItem(key(sessionId), raw);
    unsaved.delete(sessionId);
  } catch {
    unsaved.set(sessionId, raw ?? "[]");
  }
  // Comments that did not change stay the same objects, so only the file with
  // the change is drawn again.
  parsed.set(sessionId, { raw: readRaw(sessionId), comments });
  for (const listener of listeners) listener();
}

// Adds the comment, or replaces the one on the same line.
export function putComment(sessionId: string, comment: LineComment): void {
  const comments = readComments(sessionId);
  write(
    sessionId,
    comments.some((c) => isSameAnchor(c, comment))
      ? comments.map((c) => (isSameAnchor(c, comment) ? comment : c))
      : [...comments, comment],
  );
}

export function removeComment(sessionId: string, anchor: CommentAnchor): void {
  write(
    sessionId,
    readComments(sessionId).filter((c) => !isSameAnchor(c, anchor)),
  );
}

// Takes away what was sent. A comment that was edited while the send was
// pending says something else now, so it stays.
export function removeSent(sessionId: string, sent: LineComment[]): void {
  write(
    sessionId,
    readComments(sessionId).filter(
      (c) => !sent.some((s) => isSameAnchor(s, c) && writtenText(s) === writtenText(c)),
    ),
  );
}

function subscribe(onChange: () => void): () => void {
  listeners.add(onChange);
  // Another tab on the same session.
  window.addEventListener("storage", onChange);
  return () => {
    listeners.delete(onChange);
    window.removeEventListener("storage", onChange);
  };
}

export function useLineComments(sessionId: string): LineComment[] {
  return useSyncExternalStore(subscribe, () => readComments(sessionId));
}

// In the order the files are read, and by line within a file.
export function sortComments(comments: LineComment[], paths: string[]): LineComment[] {
  const rank = new Map(paths.map((path, i) => [path, i]));
  const at = (c: LineComment) => rank.get(c.path) ?? paths.length;
  return [...comments].sort(
    (a, b) =>
      at(a) - at(b) ||
      (a.path < b.path ? -1 : a.path > b.path ? 1 : 0) ||
      a.line - b.line ||
      (a.side === b.side ? 0 : a.side === "old" ? -1 : 1),
  );
}

// The message for the agent. The conversation shows it as plain text. Read as
// Markdown, a comment right below the quote would be part of it.
export function commentsMessage(comments: LineComment[]): string {
  const intro = [
    "Comments on lines of your changes.",
    "The line numbers and the quoted lines are from when each comment was written.",
  ];
  if (comments.some((c) => c.side === "old")) {
    intro.push(
      'An "old line" was deleted: its number counts in the file as it was before your changes.',
    );
  }
  const parts = comments.map(
    (c) =>
      `${c.path}, ${c.side === "old" ? "old line" : "line"} ${c.line}:\n> ${c.text}\n\n${writtenText(c)}`,
  );
  return [intro.join(" "), ...parts].join("\n\n");
}
