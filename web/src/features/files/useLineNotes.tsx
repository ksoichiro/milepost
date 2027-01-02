import { useCallback, useMemo, useState, type ReactNode, type RefObject } from "react";
import { lineId, type LineRef } from "../agent/diffLines";
import type { LineNotes } from "../agent/HunkView";
import { CommentBox } from "./CommentBox";
import {
  isSameAnchor,
  putComment,
  readComments,
  removeComment,
  useLineComments,
  writtenText,
  type CommentAnchor,
  type LineComment,
} from "./lineComments";

// The editor goes away with the focus in it, so its line takes the focus.
function focusLine(root: RefObject<Element | null>, { side, line }: LineRef) {
  root.current
    ?.querySelector<HTMLElement>(`[data-line="${side}:${line}"]`)
    ?.focus({ preventScroll: true });
}

// The comment without an open editor.
function closed({ path, side, line, text }: LineComment, body: string): LineComment {
  return { path, side, line, text, body };
}

// The comments of one file as notes below its lines. `root` holds the lines.
export function useLineNotes(
  sessionId: string,
  path: string,
  root: RefObject<Element | null>,
): LineNotes {
  const all = useLineComments(sessionId);
  // An editor without text is not kept in storage: there is nothing to lose.
  const [blank, setBlank] = useState<CommentAnchor | null>(null);
  const [focus, setFocus] = useState<{ id: string } | null>(null);

  const onPick = useCallback(
    (line: LineRef) => {
      const anchor = { path, ...line };
      const comment = readComments(sessionId).find((c) => isSameAnchor(c, anchor));
      if (comment === undefined) setBlank(anchor);
      else if (comment.draft === undefined) {
        putComment(sessionId, { ...comment, draft: comment.body });
      }
      setFocus({ id: lineId(line) });
    },
    [path, sessionId],
  );

  const notes = useMemo(() => {
    const box = (comment: LineComment): ReactNode => (
      <CommentBox
        comment={comment}
        focus={focus?.id === lineId(comment) ? focus : null}
        onChange={(text) => {
          if (text.trim() === "" && comment.body === "") {
            setBlank(comment);
            removeComment(sessionId, comment);
          } else {
            // From here on it is in storage. Once it is sent, the editor must
            // not come back empty.
            setBlank(null);
            putComment(sessionId, { ...comment, draft: text });
          }
        }}
        onAdd={() => {
          focusLine(root, comment);
          setBlank(null);
          putComment(sessionId, closed(comment, writtenText(comment)));
        }}
        onCancel={() => {
          focusLine(root, comment);
          setBlank(null);
          if (comment.body === "") removeComment(sessionId, comment);
          else putComment(sessionId, closed(comment, comment.body));
        }}
        onEdit={() => onPick(comment)}
        onDelete={() => {
          focusLine(root, comment);
          removeComment(sessionId, comment);
        }}
      />
    );

    const notes = new Map<string, ReactNode>();
    for (const comment of all) {
      if (comment.path === path) notes.set(lineId(comment), box(comment));
    }
    if (blank !== null && !notes.has(lineId(blank))) {
      const { side, line, text } = blank;
      notes.set(lineId(blank), box({ path, side, line, text, body: "", draft: "" }));
    }
    return notes;
  }, [all, blank, focus, onPick, path, root, sessionId]);

  return useMemo(() => ({ notes, onPick }), [notes, onPick]);
}
