import { ArrowLeft, Copy, X } from "lucide-react";
import { useState } from "react";
import type { TaskDetail } from "../../api/types";
import { copyLaunchText, copyTaskId } from "../../lib/launchText";
import { useAutosave } from "../../lib/useAutosave";
import styles from "./TaskHeader.module.css";

type Props = {
  task: TaskDetail;
  onSaveTitle(title: string): Promise<void>;
  onClose(): void;
};

export function TaskHeader({ task, onSaveTitle, onClose }: Props) {
  const [title, setTitle] = useState(task.title);
  // An empty title is not a valid value, so it is never sent.
  const { status, flush } = useAutosave(title, (value) => onSaveTitle(value.trim()), {
    enabled: title.trim() !== "",
    baseline: task.title,
  });

  const [seen, setSeen] = useState(task.title);
  if (task.title !== seen) {
    setSeen(task.title);
    if ((status === "idle" || status === "saved") && task.title !== title) setTitle(task.title);
  }

  return (
    <header className={styles.header}>
      <div className={styles.bar}>
        <button type="button" className={styles.back} aria-label="Back" onClick={onClose}>
          <ArrowLeft size={16} aria-hidden />
        </button>
        <span className={styles.id}>{task.display_id}</span>
        <span className={styles.spacer} />
        <button
          type="button"
          className={styles.action}
          onClick={() => copyTaskId(task)}
          title="Copy ID (y)"
        >
          <Copy size={14} aria-hidden /> Copy ID
        </button>
        <button
          type="button"
          className={styles.action}
          onClick={() => copyLaunchText(task)}
          title="Copy launch text (shift+y)"
        >
          Copy launch text
        </button>
        <button type="button" className={styles.close} aria-label="Close" onClick={onClose}>
          <X size={16} aria-hidden />
        </button>
      </div>
      <input
        className={styles.title}
        aria-label="Task title"
        value={title}
        onChange={(event) => setTitle(event.target.value)}
        onBlur={() => {
          // Leaving an emptied field puts the real title back.
          if (title.trim() === "") setTitle(task.title);
          else void flush();
        }}
        onKeyDown={(event) => {
          if (event.key === "Enter") event.currentTarget.blur();
        }}
      />
    </header>
  );
}
