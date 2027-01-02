import { memo, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import {
  foldRows,
  lineId,
  lineRef,
  numberRows,
  pairRows,
  type DiffLayout,
  type DiffRow,
  type LineRef,
  type NumberedRow,
} from "./diffLines";
import { LineText } from "./LineText";
import styles from "./CodeView.module.css";

// What stands below single lines, and what pressing a line number does.
export type LineNotes = {
  // By lineId.
  notes: Map<string, ReactNode>;
  // Stays the same function, or every line is drawn again.
  onPick: (line: LineRef) => void;
};

// The changed parts of a file with the lines around them. An unchanged run in
// between is one button that puts its lines back.
export function HunkView({
  path,
  rows,
  html,
  layout,
  notes,
}: {
  path: string;
  rows: DiffRow[];
  html: (string | undefined)[];
  layout: DiffLayout;
  notes?: LineNotes | undefined;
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

  // The row of each note. A note whose line is gone stands above the changes.
  const noted = useMemo(() => {
    const at = new Map<number, string>();
    if (notes === undefined || notes.notes.size === 0) return at;
    numbered.forEach((row, i) => {
      const id = lineId(lineRef(row));
      if (notes.notes.has(id)) at.set(i, id);
    });
    return at;
  }, [numbered, notes]);
  const found = new Set(noted.values());
  const lost = [...(notes?.notes ?? [])].filter(([id]) => !found.has(id));

  const isFolded = ({ folded, from, to }: (typeof segments)[number]) =>
    folded &&
    !openedFrom.includes(from) &&
    // A note in lines that were opened by hand must show after a reload too.
    ![...noted.keys()].some((i) => i >= from && i < to);

  // The line numbers are one tab stop per file, and the arrow keys move between
  // them. Otherwise Tab would go through every line.
  const [focused, setFocused] = useState(0);
  const shown = segments.filter((segment) => !isFolded(segment));
  const tabStop = shown.some(({ from, to }) => focused >= from && focused < to)
    ? focused
    : shown[0]?.from;

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const step = event.key === "ArrowDown" ? 1 : event.key === "ArrowUp" ? -1 : 0;
    const from = event.target as HTMLElement;
    if (step === 0 || !from.hasAttribute("data-line")) return;
    const lines = [...(box.current?.querySelectorAll<HTMLElement>("button[data-line]") ?? [])];
    event.preventDefault();
    lines[lines.indexOf(from) + step]?.focus();
  }

  const note = (index: number | null) => {
    const id = index === null ? undefined : noted.get(index);
    if (id === undefined) return null;
    return (
      <div key={`note:${id}`} role="row" className={styles.note}>
        <div role="cell">{notes?.notes.get(id)}</div>
      </div>
    );
  };
  const line = (index: number, of?: "old" | "new") => (
    <Line
      key={index}
      row={numbered[index]!}
      html={html[index]}
      width={width}
      index={index}
      of={of}
      noted={noted.has(index)}
      tabStop={index === tabStop}
      onPick={notes?.onPick}
      onFocus={setFocused}
    />
  );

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
      onKeyDown={onKeyDown}
    >
      {lost.map(([id, content]) => (
        <div key={`note:${id}`} role="row" className={styles.note}>
          <div role="cell">
            <p className={styles.lost}>This line changed after the comment was written.</p>
            {content}
          </div>
        </div>
      ))}
      {segments.map((segment) => {
        const { from, to } = segment;
        if (isFolded(segment)) {
          return (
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
          );
        }
        if (layout === "split") {
          return pairRows(rows, from, to).map(([old, now]) => [
            <div key={`${old}:${now}`} role="row" className={styles.pair}>
              {old === null ? <NoLine side="old" /> : line(old, "old")}
              {now === null ? <NoLine side="new" /> : line(now, "new")}
            </div>,
            // An unchanged line is on both sides and has one note.
            old === now ? null : note(old),
            note(now),
          ]);
        }
        return numbered.slice(from, to).map((_, i) => [line(from + i), note(from + i)]);
      })}
    </div>
  );
}

// The side of a pair that has no such line.
function NoLine({ side }: { side: "old" | "new" }) {
  return (
    <div
      role="cell"
      data-side={side}
      data-kind="none"
      className={`${styles.line} ${styles.none}`}
    />
  );
}

// One line: a row of its own, or with `of` one side of a pair. Memoized, since
// typing in a note below one line would draw every line of the file again.
const Line = memo(function Line({
  row,
  html,
  width,
  index,
  of,
  noted,
  tabStop,
  onPick,
  onFocus,
}: {
  row: NumberedRow;
  html: string | undefined;
  width: string;
  index: number;
  of: "old" | "new" | undefined;
  noted: boolean;
  tabStop: boolean;
  onPick: ((line: LineRef) => void) | undefined;
  onFocus: (index: number) => void;
}) {
  const ref = lineRef(row);
  const cell = of === undefined ? "cell" : undefined;
  const numbers = (of === undefined ? (["old", "new"] as const) : [of]).map((side) => (
    <span key={side} className={styles.num} style={{ width }} aria-hidden="true">
      {row[side]}
    </span>
  ));
  return (
    <div
      role={of === undefined ? "row" : "cell"}
      data-side={of}
      data-kind={row.kind}
      className={`${styles.line} ${styles[row.kind]}`}
    >
      {onPick === undefined ? (
        numbers
      ) : of !== undefined && of !== ref.side ? (
        // The old side of an unchanged line. It goes by its new number, so the
        // button is on that side, and this only saves the way there.
        <span className={styles.gutter} aria-hidden="true" onClick={() => onPick(ref)}>
          <span className={styles.pick}>{numbers}</span>
        </span>
      ) : (
        <span role={cell} className={styles.gutter}>
          <button
            type="button"
            className={styles.pick}
            data-line={`${ref.side}:${ref.line}`}
            data-noted={noted || undefined}
            aria-label={`Comment on ${ref.side === "old" ? "old line" : "line"} ${ref.line}`}
            tabIndex={tabStop ? 0 : -1}
            onFocus={() => onFocus(index)}
            onClick={() => onPick(ref)}
          >
            {numbers}
          </button>
        </span>
      )}
      <span role={cell} className={styles.cell}>
        <LineText text={row.text} html={html} />
      </span>
    </div>
  );
});
