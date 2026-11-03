import { useLookups } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { AskFab } from "../chat/AskFab";
import { LabelRow } from "./LabelRow";
import styles from "./LabelsScreen.module.css";

export function LabelsScreen({ prefix }: { prefix: string }) {
  const lookups = useLookups(prefix);

  if (lookups.labels === undefined) {
    return (
      <section className={styles.screen}>
        <h1 className={styles.heading}>Labels</h1>
        {lookups.isPending ? <Skeleton rows={4} /> : <p role="alert">Could not load labels.</p>}
      </section>
    );
  }

  return (
    <section className={styles.screen}>
      <div className={styles.header}>
        <h1 className={styles.heading}>Labels</h1>
      </div>
      {lookups.labels.length === 0 ? (
        <p className={styles.empty}>
          No labels yet. Create one from the Labels picker of a task (press l in its detail).
        </p>
      ) : (
        <ul className={styles.list} aria-label="Labels">
          {lookups.labels.map((label) => (
            <LabelRow key={label.id} prefix={prefix} label={label} />
          ))}
        </ul>
      )}
      {/* No "New task" button on this page, so it takes the bottom slot. */}
      <AskFab prefix={prefix} stacked={false} />
    </section>
  );
}
