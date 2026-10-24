import styles from "./Skeleton.module.css";

// Only for the first load of a project's list. Cached data renders
// immediately, so this must never stand in for a background refresh.
export function Skeleton({ rows = 8 }: { rows?: number }) {
  return (
    <div className={styles.list} aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} className={styles.row} />
      ))}
    </div>
  );
}
