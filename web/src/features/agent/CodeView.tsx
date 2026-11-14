import { useMemo } from "react";
import { allAdded, parseDiff, sides, type DiffRow } from "./diffLines";
import { languageFor } from "./highlight";
import { useHighlight } from "./useHighlight";
import styles from "./CodeView.module.css";

// A text file with syntax highlighting. A file that changed against the
// session base is drawn whole, with added lines and deleted lines (in place)
// marked, and both are highlighted: the old and the new side are highlighted
// separately so a multi-line token is colored right on each side.
export function CodeView({
  path,
  content,
  change,
  diff,
}: {
  path: string;
  content: string;
  change: string;
  diff: string;
}) {
  const lang = languageFor(path);
  const rows = useMemo<DiffRow[] | null>(() => {
    if (change === "?") return allAdded(content);
    if (diff !== "") return parseDiff(diff);
    return null;
  }, [change, content, diff]);
  const { oldText, newText } = useMemo(
    () => (rows ? sides(rows) : { oldText: "", newText: content }),
    [rows, content],
  );
  const newLines = useHighlight(newText, lang);
  const oldLines = useHighlight(oldText, rows?.some((r) => r.kind === "del") ? lang : undefined);

  if (rows === null) {
    return (
      <pre className={styles.code}>
        {newLines ? (
          <code dangerouslySetInnerHTML={{ __html: newLines.join("\n") }} />
        ) : (
          <code>{content}</code>
        )}
      </pre>
    );
  }
  let n = 0;
  let o = 0;
  return (
    <div className={styles.code} role="table" aria-label="Changes in this file">
      {rows.map((row, i) => {
        const html = row.kind === "del" ? oldLines?.[o] : newLines?.[n];
        if (row.kind !== "add") o++;
        if (row.kind !== "del") n++;
        return (
          <div
            key={i}
            role="row"
            className={`${styles.row} ${styles[row.kind]}`}
            data-kind={row.kind}
          >
            {html !== undefined ? (
              <span dangerouslySetInnerHTML={{ __html: html }} />
            ) : (
              <span>{row.text}</span>
            )}
          </div>
        );
      })}
    </div>
  );
}
