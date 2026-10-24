import { useEffect, useState, type KeyboardEvent } from "react";
import { ApiError } from "../../api/client";
import { taskListGroups, type TaskListGroup, type TaskListSearch } from "./search";
import styles from "./TaskListToolbar.module.css";

const filterDebounceMs = 200;

const groupLabels: Record<TaskListGroup, string> = {
  priority: "Priority",
  status: "Status",
  milestone: "Milestone",
};

type Props = {
  q: string;
  group: TaskListGroup;
  done: boolean;
  doneDisabled: boolean;
  // The task list query's error; only a rejected filter is shown here.
  error: unknown;
  onChange(patch: Partial<TaskListSearch>): void;
};

// The server answers 400 for filter syntax and 422 for a well-formed filter
// it cannot apply; both mean "fix the filter".
function filterError(error: unknown): string | null {
  return error instanceof ApiError && (error.status === 400 || error.status === 422)
    ? error.detail
    : null;
}

export function TaskListToolbar({ q, group, done, doneDisabled, error, onChange }: Props) {
  const [draft, setDraft] = useState(q);
  const [syncedQ, setSyncedQ] = useState(q);
  const [sent, setSent] = useState<string | null>(null);
  // The URL can change under the field (back button, a shortcut); the field
  // then shows the new value. The echo of a value this field sent is not such
  // a change: the user may have typed on since, and that text must stay.
  if (q !== syncedQ) {
    setSyncedQ(q);
    if (q === sent) setSent(null);
    else setDraft(q);
  }

  useEffect(() => {
    if (draft === q) return;
    const timer = setTimeout(() => {
      setSent(draft);
      onChange({ q: draft });
    }, filterDebounceMs);
    return () => clearTimeout(timer);
  }, [draft, q, onChange]);

  function onFilterKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === "Enter" && draft !== q) {
      event.preventDefault();
      setSent(draft);
      onChange({ q: draft });
    }
  }

  const message = filterError(error);

  return (
    <div className={styles.toolbar}>
      <div className={styles.filter}>
        <input
          type="search"
          aria-label="Filter"
          placeholder="Filter, e.g. priority:P0 type:Feature"
          className={styles.input}
          data-shortcut="filter"
          aria-invalid={message !== null || undefined}
          aria-describedby={message !== null ? "task-filter-error" : undefined}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={onFilterKeyDown}
          spellCheck={false}
          autoComplete="off"
        />
        {message !== null && (
          <p id="task-filter-error" role="alert" className={styles.error}>
            {message}
          </p>
        )}
      </div>
      <div role="group" aria-label="Group by" className={styles.segmented}>
        {taskListGroups.map((mode) => (
          <button
            key={mode}
            type="button"
            aria-pressed={group === mode}
            className={styles.segment}
            onClick={() => onChange({ group: mode })}
          >
            {groupLabels[mode]}
          </button>
        ))}
      </div>
      <label
        className={styles.toggle}
        title={
          doneDisabled ? "The filter already decides whether finished tasks are shown" : undefined
        }
      >
        <input
          type="checkbox"
          checked={done}
          disabled={doneDisabled}
          onChange={(event) => onChange({ done: event.target.checked })}
        />
        Show finished
      </label>
    </div>
  );
}
