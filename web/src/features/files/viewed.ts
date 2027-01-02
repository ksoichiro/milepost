import { useCallback, useState } from "react";
import { storageKey } from "../../lib/base";

const key = storageKey("milepost.viewedFiles");
export const viewedSessionsLimit = 50;

// What a file was like when it was marked, per path.
type Marks = Record<string, string>;
type Stored = [sessionId: string, marks: Marks][];

type Viewable = { path: string; status: string; digest?: string };

// The digest changes with the content, so a file the agent touched again is
// no longer viewed. Without one (an older runner) the status has to do.
function mark(file: Viewable): string {
  return file.digest ?? `status:${file.status}`;
}

// Storage can be disabled (private mode) or full. The marks then last as long
// as the page does.
function load(): Stored {
  let stored: unknown;
  try {
    stored = JSON.parse(localStorage.getItem(key) ?? "[]");
  } catch {
    return [];
  }
  if (!Array.isArray(stored)) return [];
  return (stored as unknown[]).filter(
    (entry): entry is Stored[number] =>
      Array.isArray(entry) &&
      typeof entry[0] === "string" &&
      typeof entry[1] === "object" &&
      entry[1] !== null,
  );
}

function marksOf(sessionId: string): Marks {
  return load().find(([id]) => id === sessionId)?.[1] ?? {};
}

function save(sessionId: string, marks: Marks): void {
  // Read again: another tab may have marked files of another session.
  const rest = load().filter(([id]) => id !== sessionId);
  const next = Object.keys(marks).length === 0 ? rest : [[sessionId, marks] as const, ...rest];
  try {
    localStorage.setItem(key, JSON.stringify(next.slice(0, viewedSessionsLimit)));
  } catch {
    // See load.
  }
}

export function useViewed(sessionId: string) {
  const [marks, setMarks] = useState(() => marksOf(sessionId));
  const isViewed = useCallback((file: Viewable) => marks[file.path] === mark(file), [marks]);
  const setViewed = useCallback(
    (file: Viewable, viewed: boolean) => {
      const next = { ...marks };
      if (viewed) next[file.path] = mark(file);
      else delete next[file.path];
      save(sessionId, next);
      setMarks(next);
    },
    [marks, sessionId],
  );
  return { isViewed, setViewed };
}
