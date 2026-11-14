import { useEffect, useState } from "react";
import { highlightLines } from "./highlight";

// HTML per line of code, or null while it loads and when there is no grammar.
// The caller shows plain text meanwhile, so a slow chunk never blocks a file.
// The result carries the input it was made for, so a stale one is never shown
// for new code.
export function useHighlight(code: string, lang: string | undefined): string[] | null {
  const [done, setDone] = useState<{ code: string; lang: string; lines: string[] } | null>(null);
  useEffect(() => {
    if (lang === undefined) return;
    let live = true;
    void highlightLines(code, lang).then((lines) => {
      if (live && lines) setDone({ code, lang, lines });
    });
    return () => {
      live = false;
    };
  }, [code, lang]);
  return done && done.code === code && done.lang === lang ? done.lines : null;
}
