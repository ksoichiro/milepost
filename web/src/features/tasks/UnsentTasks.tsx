import { CloudAlert, CloudUpload } from "lucide-react";
import { useRef } from "react";
import { QueuePanel } from "../../offline/QueueBadge";
import type { CreateEntry } from "../../offline/types";
import { useQueuePanel } from "../../offline/useQueuePanel";
import styles from "./UnsentTasks.module.css";

// Tasks created offline, above the list. They have no ID yet, so they are
// buttons that open the queue instead of rows of the listbox: selection, drag,
// bulk edits and counts only ever see tasks the server has.
export function UnsentTasks({ entries }: { entries: CreateEntry[] }) {
  const [open, setOpen] = useQueuePanel();
  const opener = useRef<HTMLButtonElement | null>(null);
  return (
    <>
      {entries.length > 0 && (
        <ul className={styles.list} aria-label="Unsent tasks">
          {entries.map((entry) => {
            const failed = entry.state !== "pending";
            const Icon = failed ? CloudAlert : CloudUpload;
            const state = failed ? "Failed" : "Not sent";
            return (
              <li key={entry.seq}>
                <button
                  type="button"
                  className={styles.row}
                  data-failed={failed || undefined}
                  aria-label={`${state}: ${entry.input.title}`}
                  onClick={(event) => {
                    opener.current = event.currentTarget;
                    setOpen(true);
                  }}
                >
                  <Icon size={14} aria-hidden className={styles.icon} />
                  <span className={styles.title}>{entry.input.title}</span>
                  <span className={styles.state}>{state}</span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
      {/* Outside the list: the panel stays open for the other entries when the
          last unsent task is sent or discarded in it. */}
      <QueuePanel
        open={open}
        onOpenChange={setOpen}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          opener.current?.focus();
        }}
      />
    </>
  );
}
