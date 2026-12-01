import { useEffect, useState, type KeyboardEvent } from "react";
import { useSearch } from "../../api/queries";
import styles from "./TaskSearchPicker.module.css";
import { TaskId } from "../../components/TaskId";

type Props = {
  // Limits the hits to one project; omitted searches everywhere.
  prefix?: string;
  // The task being edited cannot be its own parent or relation.
  exclude: string;
  onPick(displayId: string): void;
  onClose(): void;
  // Shows a "None" button when the field can be emptied.
  onClear?: () => void;
};

const typingPauseMs = 200;

export function TaskSearchPicker({ prefix, exclude, onPick, onClose, onClear }: Props) {
  const [text, setText] = useState("");
  const [debounced, setDebounced] = useState("");
  const [active, setActive] = useState(0);

  useEffect(() => {
    const timer = setTimeout(() => setDebounced(text.trim()), typingPauseMs);
    return () => clearTimeout(timer);
  }, [text]);

  const q = debounced === "" ? "" : prefix ? `project:${prefix} ${debounced}` : debounced;
  const hits = (useSearch(q).data ?? []).filter((hit) => hit.task.display_id !== exclude);

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    // A key the drag guard already handled is not handled again.
    if (event.defaultPrevented) return;
    if (event.key === "ArrowDown") setActive((i) => Math.min(i + 1, hits.length - 1));
    else if (event.key === "ArrowUp") setActive((i) => Math.max(i - 1, 0));
    else if (event.key === "Enter") {
      const hit = hits[active];
      if (hit) onPick(hit.task.display_id);
    } else if (event.key === "Escape") onClose();
    else return;
    // Escape must close only the picker, not the detail behind it.
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <div className={styles.picker}>
      <input
        className={styles.input}
        role="combobox"
        aria-label="Search tasks"
        aria-expanded={hits.length > 0}
        aria-controls="task-search-results"
        placeholder="Search by title or ID"
        autoFocus
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
      />
      <div id="task-search-results" role="listbox" aria-label="Results" className={styles.results}>
        {hits.map((hit, index) => (
          <div
            key={hit.task.id}
            role="option"
            aria-selected={index === active}
            data-active={index === active || undefined}
            className={styles.option}
            onMouseMove={() => setActive(index)}
            onClick={() => onPick(hit.task.display_id)}
          >
            <TaskId id={hit.task.display_id} /> {hit.task.title}
          </div>
        ))}
      </div>
      <div className={styles.actions}>
        {onClear && (
          <button type="button" className={styles.link} onClick={onClear}>
            None
          </button>
        )}
        <button type="button" className={styles.link} onClick={onClose}>
          Cancel
        </button>
      </div>
    </div>
  );
}
