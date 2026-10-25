import { useEffect, useState } from "react";
import { useStartRefine } from "../../api/mutations";
import { useRefineStatus } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import styles from "../task-detail/TaskHeader.module.css";

function elapsed(since: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - new Date(since).getTime()) / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

export function RefineButton({ task }: { task: TaskDetail }) {
  const status = useRefineStatus();
  const start = useStartRefine(task.display_id);
  const running = task.refinements?.find((run) => run.state === "running");
  const startedAt = running?.process_started_at ?? null;

  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (startedAt === null) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [startedAt]);

  const busy = running !== undefined || start.isPending;
  // While the status is loading the button stays enabled; the server refuses
  // an unavailable start anyway.
  const unavailable = status.data?.available === false;
  const label = !busy
    ? "Refine"
    : startedAt === null
      ? "Waiting..."
      : `Refining... ${elapsed(startedAt, now)}`;

  return (
    <button
      type="button"
      className={styles.action}
      disabled={busy || unavailable}
      title={unavailable ? status.data?.reason : undefined}
      onClick={() => start.mutate()}
    >
      {label}
    </button>
  );
}
