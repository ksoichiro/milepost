import { Loader, TriangleAlert, Wand2 } from "lucide-react";
import type { MouseEvent } from "react";
import type { InboxSort, Task } from "../../api/types";
import { sortView, useMoveToCandidate, useStartSort } from "./sorting";
import styles from "./Sorting.module.css";

type Props = {
  inbox: string;
  task: Task;
  sort: InboxSort | undefined;
};

// A click on a control must not also select or open the row.
function stop(event: MouseEvent) {
  event.stopPropagation();
}

// The sort state of an inbox row, its candidate buttons and "Sort", so the
// morning triage settles a task without opening it (inbox design 3.2).
export function SortRowControls({ inbox, task, sort }: Props) {
  const view = sortView(sort);
  const start = useStartSort(inbox);
  const candidate = useMoveToCandidate(inbox);
  return (
    <span className={styles.row} onClick={stop} onDoubleClick={stop}>
      {view === "running" && (
        <span
          className={styles.state}
          data-state="running"
          role="img"
          aria-label="Sort running"
          title="Sort running"
        >
          <Loader size={13} aria-hidden="true" />
        </span>
      )}
      {view === "failed" && (
        <span
          className={styles.state}
          data-state="failed"
          role="img"
          aria-label="Sort failed"
          title={`Sort failed: ${sort?.error_detail ?? ""}`}
        >
          <TriangleAlert size={13} aria-hidden="true" />
        </span>
      )}
      {view === "choice" &&
        (sort?.candidates ?? []).map((c) => (
          <button
            key={c.project}
            type="button"
            className={styles.candidate}
            title={c.reason}
            aria-label={`Move ${task.display_id} to ${c.project}`}
            tabIndex={-1}
            disabled={candidate.pending}
            onClick={() => void candidate.move(task, c.project)}
          >
            → {c.project}
          </button>
        ))}
      <button
        type="button"
        className={styles.sortButton}
        aria-label={`Sort ${task.display_id}`}
        title="Sort: rewrite the task and move it to its project"
        tabIndex={-1}
        disabled={view === "running" || start.pending}
        onClick={() => void start.start(task)}
      >
        <Wand2 size={13} aria-hidden="true" />
        Sort
      </button>
    </span>
  );
}
