import { useMemo } from "react";
import { allAdded, parseDiff, plainRows, sides, type DiffRow } from "./diffLines";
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
  const changed = change === "?" || diff !== "";
  const rows = useMemo<DiffRow[]>(() => {
    if (change === "?") return allAdded(content);
    if (diff !== "") return parseDiff(diff);
    return plainRows(content);
  }, [change, content, diff]);
  const { oldText, newText } = useMemo(() => sides(rows), [rows]);
  const newLines = useHighlight(newText, lang);
  const oldLines = useHighlight(oldText, rows.some((r) => r.kind === "del") ? lang : undefined);

  // Line numbers are those of the new file; a deleted line has none. The
  // gutter is as wide as the largest one so the numbers line up.
  const total = rows.filter((r) => r.kind !== "del").length;
  const width = `${String(Math.max(total, 1)).length}ch`;
  let n = 0;
  let o = 0;
  return (
    <div
      className={styles.code}
      {...(changed ? { role: "table", "aria-label": "Changes in this file" } : {})}
    >
      {rows.map((row, i) => {
        const html = row.kind === "del" ? oldLines?.[o] : newLines?.[n];
        if (row.kind !== "add") o++;
        if (row.kind !== "del") n++;
        return (
          <div
            key={i}
            {...(changed ? { role: "row" } : {})}
            className={`${styles.row} ${changed ? styles[row.kind] : ""}`}
            data-kind={row.kind}
          >
            <span className={styles.num} style={{ width }} aria-hidden="true">
              {row.kind === "del" ? "" : n}
            </span>
            {html !== undefined ? (
              <span className={styles.text} dangerouslySetInnerHTML={{ __html: html }} />
            ) : (
              <span className={styles.text}>{row.text}</span>
            )}
          </div>
        );
      })}
    </div>
  );
}
