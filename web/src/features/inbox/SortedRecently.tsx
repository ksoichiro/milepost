import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { api, ApiError, expectData } from "../../api/client";
import { queryKeys, useMovedOut } from "../../api/queries";
import type { MovedOutTask } from "../../api/types";
import styles from "./SortedRecently.module.css";

// Below the inbox's open tasks: what left the inbox in the last 7 days, so a
// wrong move is found here and undone with one tap instead of by searching
// the activity log.
export function SortedRecently({ prefix }: { prefix: string }) {
  const moved = useMovedOut(prefix, true).data ?? [];
  if (moved.length === 0) return null;
  return (
    <section className={styles.section} aria-labelledby="sorted-recently">
      <h2 id="sorted-recently" className={styles.heading}>
        Sorted recently
      </h2>
      <ul className={styles.list}>
        {moved.map((entry) => (
          <MovedRow key={entry.task.id} inbox={prefix} entry={entry} />
        ))}
      </ul>
    </section>
  );
}

function MovedRow({ inbox, entry }: { inbox: string; entry: MovedOutTask }) {
  const queryClient = useQueryClient();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const { task } = entry;

  async function moveBack() {
    setPending(true);
    setError(null);
    try {
      expectData(
        await api.POST("/api/v1/tasks/{id}/project", {
          params: { path: { id: task.display_id } },
          body: { project: inbox },
        }),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(task.prefix) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.movedOut(inbox) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects });
    } catch (err) {
      // A refused move (work already started there, say) says why as is.
      setError(err instanceof ApiError ? err.detail : "Could not reach the server.");
      setPending(false);
    }
  }

  return (
    <li className={styles.row}>
      <span className={styles.ids}>
        {entry.old_display_id} →{" "}
        <Link
          to="/p/$prefix/tasks/$id"
          params={{ prefix: task.prefix, id: task.display_id }}
          aria-label={`${task.display_id} in ${task.prefix}`}
        >
          {task.display_id}
        </Link>
      </span>
      <span className={styles.title}>{task.title}</span>
      <button
        type="button"
        className={styles.button}
        disabled={pending}
        aria-label={`Move ${task.display_id} back to the inbox`}
        onClick={() => void moveBack()}
      >
        Move back
      </button>
      {error !== null && (
        <span className={styles.error} role="alert">
          {error}
        </span>
      )}
    </li>
  );
}
