import { Link } from "@tanstack/react-router";
import { withLabelFilter } from "./filter";
import { labelStyle } from "./labelStyle";
import styles from "./LabelChip.module.css";

type Props = {
  prefix: string;
  label: { name: string; color: string };
};

export function LabelSwatch({ color }: { color: string }) {
  return <span className={styles.swatch} style={labelStyle(color)} aria-hidden="true" />;
}

// Opens the task list filtered by the label. Used inside rows that select or
// open on click, so the click stops here.
export function LabelChip({ prefix, label }: Props) {
  return (
    <Link
      className={styles.chip}
      style={labelStyle(label.color)}
      to="/p/$prefix"
      params={{ prefix }}
      search={(prev: Record<string, unknown>) => ({
        ...prev,
        q: withLabelFilter(prev.q, label.name),
        // The detail's own tab and session mean nothing on the plain list.
        tab: undefined,
        session: undefined,
      })}
      title={label.name}
      onClick={(event) => event.stopPropagation()}
      onDoubleClick={(event) => event.stopPropagation()}
    >
      <span className={styles.dot} aria-hidden="true" />
      <span className={styles.name}>{label.name}</span>
    </Link>
  );
}
