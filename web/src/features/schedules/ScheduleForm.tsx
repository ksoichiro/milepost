import { useId } from "react";
import { useCronPreview } from "../../api/queries";
import type { Status } from "../../api/types";
import { Select } from "../../components/Select";
import { formatDateTime } from "../../lib/dateTime";
import styles from "./ScheduleForm.module.css";

export type ScheduleFields = {
  cron: string;
  // "" is the project default.
  status: string;
  skipIfOpen: boolean;
};

// Created tasks in a todo status are candidates for auto start, so say what
// else has to hold before an agent picks one up.
const todoHint =
  "Agents start on these tasks only when auto start is on for this project and the time is inside its window.";

export function CronPreview({ preview }: { preview: ReturnType<typeof useCronPreview> }) {
  if (preview.error !== null) {
    return (
      <p className={styles.error} role="alert">
        {preview.error}
      </p>
    );
  }
  if (preview.next.length === 0) return null;
  return (
    <ul className={styles.preview} aria-label="Next runs">
      {preview.next.map((at) => (
        <li key={at}>{formatDateTime(new Date(at))}</li>
      ))}
    </ul>
  );
}

// The expression, status and skip option, shared by the New schedule form and
// the in-place editor of a row.
export function ScheduleFields({
  value,
  onChange,
  statuses,
  preview,
}: {
  value: ScheduleFields;
  onChange(next: ScheduleFields): void;
  statuses: Status[];
  preview: ReturnType<typeof useCronPreview>;
}) {
  const id = useId();
  const chosen = statuses.find((status) => status.name === value.status);
  return (
    <>
      <div className={styles.field}>
        <label htmlFor={`${id}-cron`}>Cron expression</label>
        <input
          id={`${id}-cron`}
          className={styles.input}
          placeholder="0 9 * * 1"
          value={value.cron}
          aria-invalid={preview.error !== null}
          onChange={(changed) => onChange({ ...value, cron: changed.target.value })}
        />
        <small className={styles.hint}>
          Five fields: minute, hour, day of month, month, day of week. Times are in the server's
          local time.
        </small>
        <CronPreview preview={preview} />
      </div>
      <div className={styles.field}>
        <label htmlFor={`${id}-status`}>Status of created tasks</label>
        <Select
          id={`${id}-status`}
          value={value.status}
          onChange={(next) => onChange({ ...value, status: next })}
          options={[
            { value: "", label: "Project default" },
            ...statuses.map((status) => ({ value: status.name, label: status.name })),
          ]}
        />
        {chosen?.category === "todo" && <small className={styles.hint}>{todoHint}</small>}
      </div>
      <label className={styles.check}>
        <input
          type="checkbox"
          checked={value.skipIfOpen}
          onChange={(changed) => onChange({ ...value, skipIfOpen: changed.target.checked })}
        />
        Skip while the previous task is open
      </label>
    </>
  );
}
