import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Wand2 } from "lucide-react";
import { queryKeys, useInboxSort } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import { sortView, useMoveToCandidate, useSettleFinishedSorts, useStartSort } from "./sorting";
import styles from "./Sorting.module.css";

// Above the comments of an inbox task: "Sort", the state of the newest run
// and the projects it offers, each with its reason.
export function SortPanel({ inbox, task }: { inbox: string; task: TaskDetail }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const sort = useInboxSort(task.display_id, true).data;
  // The finished run rewrote the task or moved it: show it as it is now.
  useSettleFinishedSorts(inbox, sort ? [sort] : undefined, (done) => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.inboxSorts(inbox) });
    if (done.outcome === "moved" && done.moved_to !== "") {
      const [prefix] = done.moved_to.split("-");
      void navigate({
        to: "/p/$prefix/tasks/$id",
        params: { prefix: prefix ?? "", id: done.moved_to },
      });
      return;
    }
    void queryClient.invalidateQueries({ queryKey: queryKeys.task(task.display_id) });
  });
  const view = sortView(sort);
  const start = useStartSort(inbox);
  const candidate = useMoveToCandidate(inbox);

  async function moveTo(project: string) {
    const moved = await candidate.move(task, project);
    if (moved) {
      await navigate({
        to: "/p/$prefix/tasks/$id",
        params: { prefix: moved.prefix, id: moved.display_id },
      });
    }
  }

  return (
    <section className={styles.panel} aria-label="Sort">
      <div className={styles.panelHead}>
        <h3 className={styles.heading}>Sort</h3>
        <span className={styles.status}>
          {view === "running"
            ? "Sorting…"
            : view === "failed"
              ? `Sort failed: ${sort?.error_detail ?? ""}`
              : view === "choice"
                ? "Pick the project this task belongs to."
                : sort
                  ? "Sorted. See the comment below."
                  : "Rewrite the task and move it to the project it belongs to."}
        </span>
        <button
          type="button"
          className={styles.sortButton}
          disabled={view === "running" || start.pending}
          onClick={() => void start.start(task)}
        >
          <Wand2 size={13} aria-hidden="true" />
          {sort ? "Sort again" : "Sort"}
        </button>
      </div>
      {view === "choice" && (
        <ul className={styles.candidates}>
          {(sort?.candidates ?? []).map((c) => (
            <li key={c.project} className={styles.candidateRow}>
              <button
                type="button"
                className={styles.candidate}
                disabled={candidate.pending}
                onClick={() => void moveTo(c.project)}
              >
                Move to {c.project}
              </button>
              <span className={styles.reason}>{c.reason}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
