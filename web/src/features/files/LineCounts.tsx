import styles from "./FilesView.module.css";

export function LineCounts({ additions, deletions }: { additions?: number; deletions?: number }) {
  if (additions === undefined && deletions === undefined) return null;
  const added = additions ?? 0;
  const deleted = deletions ?? 0;
  return (
    <span
      className={styles.counts}
      role="img"
      aria-label={`${added} lines added, ${deleted} deleted`}
    >
      <span className={styles.added}>+{added}</span>{" "}
      <span className={styles.deleted}>−{deleted}</span>
    </span>
  );
}
