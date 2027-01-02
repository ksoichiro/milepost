import { useMemo, useRef, useState } from "react";
import {
  foldRows,
  numberRows,
  pairRows,
  type DiffLayout,
  type DiffRow,
  type NumberedRow,
} from "./diffLines";
import { LineText } from "./LineText";
import styles from "./CodeView.module.css";

// The changed parts of a file with the lines around them. An unchanged run in
// between is one button that puts its lines back.
export function HunkView({
  path,
  rows,
  html,
  layout,
}: {
  path: string;
  rows: DiffRow[];
  html: (string | undefined)[];
  layout: DiffLayout;
}) {
  const numbered = useMemo(() => numberRows(rows), [rows]);
  const segments = useMemo(() => foldRows(rows), [rows]);
  // Row indexes mean nothing once the file changed, so what was opened is
  // remembered together with the rows it belongs to.
  const [opened, setOpened] = useState<{ rows: DiffRow[]; from: number[] }>({ rows, from: [] });
  const openedFrom = opened.rows === rows ? opened.from : [];
  // Selecting text in split would take both files line by line, so only the
  // side where the selection starts can be selected.
  const [side, setSide] = useState<"old" | "new" | undefined>(undefined);
  const box = useRef<HTMLDivElement>(null);
  const last = numbered.reduce((max, row) => Math.max(max, row.old ?? 0, row.new ?? 0), 1);
  const width = `${String(last).length}ch`;

  return (
    <div
      ref={box}
      role="table"
      aria-label={`Changes in ${path}`}
      tabIndex={-1}
      className={styles.hunks}
      data-layout={layout}
      data-select={layout === "split" ? side : undefined}
      onMouseDown={(event) => {
        const cell = (event.target as Element).closest("[data-side]");
        const next = cell?.getAttribute("data-side");
        if (next === "old" || next === "new") setSide(next);
      }}
    >
      {segments.map(({ folded, from, to }) =>
        folded && !openedFrom.includes(from) ? (
          <div key={from} role="row" className={styles.fold}>
            <span role="cell">
              <button
                type="button"
                className={styles.foldButton}
                onClick={() => {
                  setOpened({ rows, from: [...openedFrom, from] });
                  // The button goes away, and the focus with it.
                  box.current?.focus({ preventScroll: true });
                }}
              >
                Show {to - from} unchanged lines
              </button>
            </span>
          </div>
        ) : layout === "split" ? (
          pairRows(rows, from, to).map(([old, now]) => (
            <div key={`${old}:${now}`} role="row" className={styles.pair}>
              <Half side="old" row={at(numbered, old)} html={at(html, old)} width={width} />
              <Half side="new" row={at(numbered, now)} html={at(html, now)} width={width} />
            </div>
          ))
        ) : (
          numbered.slice(from, to).map((row, i) => (
            <div
              key={from + i}
              role="row"
              className={`${styles.line} ${styles[row.kind]}`}
              data-kind={row.kind}
            >
              <span className={styles.num} style={{ width }} aria-hidden="true">
                {row.old}
              </span>
              <span className={styles.num} style={{ width }} aria-hidden="true">
                {row.new}
              </span>
              <span role="cell" className={styles.cell}>
                <LineText text={row.text} html={html[from + i]} />
              </span>
            </div>
          ))
        ),
      )}
    </div>
  );
}

function at<T>(list: T[], index: number | null): T | undefined {
  return index === null ? undefined : list[index];
}

function Half({
  side,
  row,
  html,
  width,
}: {
  side: "old" | "new";
  row: NumberedRow | undefined;
  html: string | undefined;
  width: string;
}) {
  return (
    <div
      role="cell"
      data-side={side}
      data-kind={row?.kind ?? "none"}
      className={`${styles.line} ${row === undefined ? styles.none : styles[row.kind]}`}
    >
      <span className={styles.num} style={{ width }} aria-hidden="true">
        {row?.[side]}
      </span>
      {row !== undefined && (
        <span className={styles.cell}>
          <LineText text={row.text} html={html} />
        </span>
      )}
    </div>
  );
}
