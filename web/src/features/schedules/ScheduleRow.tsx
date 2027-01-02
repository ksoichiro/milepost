import * as Dialog from "@radix-ui/react-dialog";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { DialogContent } from "../../components/DialogContent";
import { useDeleteSchedule, useUpdateSchedule } from "../../api/mutations";
import { useCronPreview } from "../../api/queries";
import type { Schedule, Status } from "../../api/types";
import { formatDateTime } from "../../lib/dateTime";
import { ScheduleFields, type ScheduleFields as Fields } from "./ScheduleForm";
import styles from "./ScheduleRow.module.css";

type Props = {
  prefix: string;
  schedule: Schedule;
  statuses: Status[];
};

export function ScheduleRow({ prefix, schedule, statuses }: Props) {
  const update = useUpdateSchedule(prefix);
  const remove = useDeleteSchedule(prefix);
  const [editing, setEditing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const next = schedule.next_runs?.[0];
  const last = schedule.last_task;

  return (
    <li className={styles.row}>
      <div className={styles.line}>
        <div className={styles.main}>
          <Link
            className={styles.title}
            to="/p/$prefix/tasks/$id"
            params={{ prefix, id: schedule.template.display_id }}
          >
            {schedule.template.title}
          </Link>
          <span className={styles.meta}>
            <code className={styles.cron}>{schedule.cron}</code>
            {" · Next run: "}
            {schedule.enabled && next !== undefined ? formatDateTime(new Date(next)) : "—"}
            {" · Status: "}
            {schedule.status ?? "Project default"}
            {schedule.skip_if_open && " · Skips while the previous task is open"}
          </span>
          <span className={styles.meta}>
            {"Last created: "}
            {last === null ? (
              "—"
            ) : (
              <Link
                to="/p/$prefix/tasks/$id"
                params={{ prefix, id: last.display_id }}
                aria-label={`Last created ${last.display_id}`}
              >
                {last.display_id} {last.title}
              </Link>
            )}
          </span>
        </div>
        <label className={styles.toggle}>
          <input
            type="checkbox"
            role="switch"
            checked={schedule.enabled}
            disabled={update.isPending}
            onChange={(changed) =>
              update.mutate({ id: schedule.id, patch: { enabled: changed.target.checked } })
            }
          />
          Enabled
        </label>
        <button
          type="button"
          className={styles.button}
          aria-expanded={editing}
          onClick={() => setEditing(!editing)}
        >
          Edit
        </button>
        <button type="button" className={styles.danger} onClick={() => setConfirming(true)}>
          Delete
        </button>
      </div>
      {editing && (
        <Editor
          schedule={schedule}
          statuses={statuses}
          saving={update.isPending}
          onCancel={() => setEditing(false)}
          onSave={(fields) =>
            update.mutate(
              {
                id: schedule.id,
                patch: {
                  cron: fields.cron.trim(),
                  skip_if_open: fields.skipIfOpen,
                  ...(fields.status === "" ? { clear_status: true } : { status: fields.status }),
                },
              },
              { onSuccess: () => setEditing(false) },
            )
          }
        />
      )}
      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <DialogContent className={styles.dialog} role="alertdialog">
            <Dialog.Title className={styles.dialogTitle}>Delete schedule</Dialog.Title>
            <Dialog.Description className={styles.dialogText}>
              The template task {schedule.template.display_id} is deleted too. Tasks the schedule
              already created stay.
            </Dialog.Description>
            <div className={styles.dialogActions}>
              <Dialog.Close className={styles.button} type="button">
                Cancel
              </Dialog.Close>
              <button
                type="button"
                className={styles.danger}
                disabled={remove.isPending}
                onClick={() =>
                  remove.mutate(schedule.id, { onSuccess: () => setConfirming(false) })
                }
              >
                Delete schedule
              </button>
            </div>
          </DialogContent>
        </Dialog.Portal>
      </Dialog.Root>
    </li>
  );
}

// Mounted only while editing, so the draft starts from the server's values
// every time it opens.
function Editor({
  schedule,
  statuses,
  saving,
  onSave,
  onCancel,
}: {
  schedule: Schedule;
  statuses: Status[];
  saving: boolean;
  onSave(fields: Fields): void;
  onCancel(): void;
}) {
  const [fields, setFields] = useState<Fields>({
    cron: schedule.cron,
    status: schedule.status ?? "",
    skipIfOpen: schedule.skip_if_open,
  });
  const preview = useCronPreview(fields.cron);
  return (
    <div className={styles.editor}>
      <ScheduleFields value={fields} onChange={setFields} statuses={statuses} preview={preview} />
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          disabled={!preview.ready || saving}
          onClick={() => onSave(fields)}
        >
          Save
        </button>
        <button type="button" className={styles.button} onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}
