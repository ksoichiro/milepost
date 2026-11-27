import { useLookups, useSchedules } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { AskFab } from "../chat/AskFab";
import { NewScheduleForm } from "./NewScheduleForm";
import { ScheduleRow } from "./ScheduleRow";
import styles from "./SchedulesScreen.module.css";

export function SchedulesScreen({ prefix }: { prefix: string }) {
  const schedules = useSchedules(prefix);
  const lookups = useLookups(prefix);

  if (schedules.data === undefined || lookups.statuses === undefined) {
    return (
      <section className={styles.screen}>
        <h1 className={styles.heading}>Schedules</h1>
        {schedules.isError || lookups.error ? (
          <p role="alert">Could not load schedules.</p>
        ) : (
          <Skeleton rows={4} />
        )}
      </section>
    );
  }

  return (
    <section className={styles.screen}>
      <div className={styles.header}>
        <h1 className={styles.heading}>Schedules</h1>
      </div>
      <p className={styles.hint}>
        A schedule creates a task from a template on a cron schedule, for example a weekly review
        every Monday at 9:00. Fill in the form to add one.
      </p>
      <NewScheduleForm prefix={prefix} statuses={lookups.statuses} />
      {schedules.data.length === 0 ? (
        <p className={styles.empty}>No schedules yet.</p>
      ) : (
        <ul className={styles.list} aria-label="Schedules">
          {schedules.data.map((schedule) => (
            <ScheduleRow
              key={schedule.id}
              prefix={prefix}
              schedule={schedule}
              statuses={lookups.statuses ?? []}
            />
          ))}
        </ul>
      )}
      {/* No "New task" button on this page, so it takes the bottom slot. */}
      <AskFab prefix={prefix} stacked={false} />
    </section>
  );
}
