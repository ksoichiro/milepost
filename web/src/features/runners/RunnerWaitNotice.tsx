import { Hourglass, Unplug } from "lucide-react";
import type { RunnerWait } from "../../api/types";
import styles from "./RunnerWaitNotice.module.css";
import { runnerLabel, sinceText, waitText } from "./runnerText";

// Says in place that something waits for a runner, and takes it back. Nothing
// has to be pressed when the runner is there again.
export function RunnerWaitNotice({
  what,
  wait,
  onCancel,
  canceling = false,
}: {
  // Named where the place does not say what waits.
  what?: string;
  wait: RunnerWait;
  onCancel?: () => void;
  canceling?: boolean;
}) {
  return (
    <div className={styles.notice} role="status">
      <Hourglass size={14} aria-hidden className={styles.icon} />
      <span className={styles.text}>
        {what !== undefined && <strong>{what}: </strong>}
        {waitText(wait)}
      </span>
      {onCancel !== undefined && (
        <button type="button" className={styles.button} disabled={canceling} onClick={onCancel}>
          Cancel
        </button>
      )}
    </div>
  );
}

// A session whose runner cannot be reached. Its conversation can be read. The
// agent talks to the server itself, so it may still take messages.
export function RunnerOfflineNotice({ wait }: { wait: RunnerWait }) {
  return (
    <div className={styles.notice} role="status">
      <Unplug size={14} aria-hidden className={styles.icon} />
      <span className={styles.text}>
        <strong>Runner offline</strong>
        {wait.since !== undefined && ` since ${sinceText(wait.since)}`}. Messages are delivered at
        once while the agent can be reached. Otherwise they wait until {runnerLabel(wait.runner)} is
        back.
      </span>
    </div>
  );
}
