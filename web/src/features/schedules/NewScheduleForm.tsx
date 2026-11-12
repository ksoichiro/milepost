import { useId, useState } from "react";
import { useCreateSchedule } from "../../api/mutations";
import { useCronPreview } from "../../api/queries";
import type { Status } from "../../api/types";
import { ScheduleFields, type ScheduleFields as Fields } from "./ScheduleForm";
import styles from "./ScheduleForm.module.css";

const empty: Fields = { cron: "", status: "", skipIfOpen: false };

export function NewScheduleForm({ prefix, statuses }: { prefix: string; statuses: Status[] }) {
  const id = useId();
  const create = useCreateSchedule(prefix);
  const [title, setTitle] = useState("");
  const [fields, setFields] = useState<Fields>(empty);
  const preview = useCronPreview(fields.cron);
  const canSubmit = title.trim() !== "" && preview.ready && !create.isPending;

  function submit() {
    create.mutate(
      {
        title: title.trim(),
        cron: fields.cron.trim(),
        ...(fields.status !== "" ? { status: fields.status } : {}),
        ...(fields.skipIfOpen ? { skip_if_open: true } : {}),
      },
      {
        onSuccess: () => {
          setTitle("");
          setFields(empty);
        },
      },
    );
  }

  return (
    <form
      className={styles.form}
      aria-label="New schedule"
      onSubmit={(submitted) => {
        submitted.preventDefault();
        if (canSubmit) submit();
      }}
    >
      <h2 className={styles.formHeading}>New schedule</h2>
      <div className={styles.field}>
        <label htmlFor={`${id}-title`}>Title</label>
        <input
          id={`${id}-title`}
          className={styles.input}
          value={title}
          onChange={(changed) => setTitle(changed.target.value)}
        />
        <small className={styles.hint}>Use {"{date}"} for the date of the run.</small>
      </div>
      <ScheduleFields value={fields} onChange={setFields} statuses={statuses} preview={preview} />
      <div className={styles.actions}>
        <button type="submit" className={styles.button} disabled={!canSubmit}>
          Create schedule
        </button>
      </div>
    </form>
  );
}
