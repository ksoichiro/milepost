import { useNavigate } from "@tanstack/react-router";
import { useUpdateRelationCandidate } from "../../api/mutations";
import type { components } from "../../api/schema";
import styles from "./RelationSuggestions.module.css";
import { TaskId } from "../../components/TaskId";

type Candidate = components["schemas"]["RelationCandidate"];

const kindText: Record<string, string> = {
  duplicates: "Looks like a duplicate of",
  duplicated_by: "Looks like it is duplicated by",
  related: "Looks related to",
};

// The cards of the newest scan: one per candidate the owner has not decided on.
// Linked candidates already show in the list above, dismissed ones are hidden.
export function RelationSuggestions({
  taskId,
  prefix,
  scan,
}: {
  taskId: string;
  prefix: string;
  scan: components["schemas"]["RelationScan"] | null | undefined;
}) {
  const navigate = useNavigate();
  const update = useUpdateRelationCandidate(taskId);
  if (!scan) return null;
  if (scan.state === "running") {
    return (
      <p className={styles.note} role="status">
        Looking for duplicate and related tasks…
      </p>
    );
  }
  if (scan.state === "failed") {
    return (
      <p className={styles.error} role="alert">
        The scan failed. {scan.error}
      </p>
    );
  }
  const candidates = scan.candidates ?? [];
  if (candidates.length === 0) {
    return (
      <p className={styles.note} role="status">
        No duplicate or related tasks found among {scan.compared} tasks.
      </p>
    );
  }
  const pending = candidates.filter((c: Candidate) => c.status === "pending");
  if (pending.length === 0) return null;
  return (
    <ul className={styles.list} aria-label="Suggested links">
      {pending.map((c) => (
        <li key={c.id} className={styles.card}>
          <div className={styles.head}>
            <span className={styles.kind}>{kindText[c.kind] ?? "Looks related to"}</span>
            <button
              type="button"
              className={styles.target}
              onClick={() =>
                void navigate({
                  to: "/p/$prefix/tasks/$id",
                  params: { prefix, id: c.display_id },
                  search: true,
                })
              }
            >
              <TaskId id={c.display_id} /> {c.title}
            </button>
          </div>
          {c.reason !== "" && <p className={styles.reason}>{c.reason}</p>}
          <div className={styles.actions}>
            <button
              type="button"
              className={styles.primary}
              disabled={update.isPending}
              onClick={() => update.mutate({ candidateId: c.id, status: "linked" })}
            >
              Link
            </button>
            <button
              type="button"
              className={styles.secondary}
              disabled={update.isPending}
              onClick={() => update.mutate({ candidateId: c.id, status: "dismissed" })}
            >
              Dismiss
            </button>
          </div>
        </li>
      ))}
    </ul>
  );
}
