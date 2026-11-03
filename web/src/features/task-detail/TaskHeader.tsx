import { ArrowLeft, Copy, X } from "lucide-react";
import { useRef, useState } from "react";
import type { TaskDetail } from "../../api/types";
import { copyLaunchText, copyTaskId } from "../../lib/launchText";
import { useAutosave } from "../../lib/useAutosave";
import { AGENT_BUSY, FINISH_RUNNING } from "../agent/useAgentStart";
import { RefineButton } from "../refine/RefineButton";
import { TitleMarquee } from "../../components/TitleMarquee";
import { useTitleOverflow } from "../../lib/marquee";
import styles from "./TaskHeader.module.css";

type Props = {
  task: TaskDetail;
  // Why the task cannot be started in Paseo (the button is hidden), or null.
  startReason: string | null;
  onStart(): void;
  // Why an agent session cannot be started, or null. The button is hidden,
  // except for AGENT_BUSY, which shows it disabled.
  agentReason: string | null;
  onStartAgent(): void;
  // Opens the Ask tab about this task.
  onAsk(): void;
  onSaveTitle(title: string): Promise<void>;
  onClose(): void;
};

export function TaskHeader({
  task,
  startReason,
  onStart,
  agentReason,
  onStartAgent,
  onAsk,
  onSaveTitle,
  onClose,
}: Props) {
  const [title, setTitle] = useState(task.title);
  // An empty title is not a valid value, so it is never sent.
  const { status, flush } = useAutosave(title, (value) => onSaveTitle(value.trim()), {
    enabled: title.trim() !== "",
    baseline: task.title,
  });

  // Set by Escape so the blur it causes does not save the draft it threw away.
  const reverting = useRef(false);

  // A long title scrolls in a marquee, except while it is being edited.
  const input = useRef<HTMLInputElement>(null);
  const [focused, setFocused] = useState(false);
  const shift = useTitleOverflow(input, title);
  const marquee = shift > 0 && !focused;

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
        {(agentReason === null || agentReason === AGENT_BUSY || agentReason === FINISH_RUNNING) && (
          <button
            type="button"
            className={styles.action}
            onClick={onStartAgent}
            disabled={agentReason !== null}
            title={agentReason ?? `Start an agent on ${task.display_id} (shift+a)`}
          >
            Start agent
          </button>
        )}
        {startReason === null && (
          <button
            type="button"
            className={styles.action}
            onClick={onStart}
            title={`Start ${task.display_id} in Paseo`}
          >
            Start in Paseo
          </button>
        )}
        <RefineButton task={task} />
        <button
          type="button"
          className={styles.action}
          onClick={onAsk}
          title={`Ask about ${task.display_id} (q)`}
        >
          Ask about this
        </button>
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
      <div className={styles.titleWrap}>
        <input
          ref={input}
          className={marquee ? `${styles.title} ${styles.titleUnderMarquee}` : styles.title}
          aria-label="Task title"
          data-shortcut="detail-title"
          value={title}
          onChange={(event) => setTitle(event.target.value)}
          onFocus={() => setFocused(true)}
          onBlur={() => {
            setFocused(false);
            if (reverting.current) {
              reverting.current = false;
              return;
            }
            // Leaving an emptied field puts the real title back.
            if (title.trim() === "") setTitle(task.title);
            else void flush();
          }}
          onKeyDown={(event) => {
            // Enter or Escape during IME composition confirms or cancels the
            // conversion, not the title. A key the drag guard already handled
            // is not handled again.
            if (event.nativeEvent.isComposing || event.defaultPrevented) return;
            if (event.key === "Enter") event.currentTarget.blur();
            else if (event.key === "Escape") {
              // Escape leaves the field instead of closing the detail.
              event.preventDefault();
              event.stopPropagation();
              reverting.current = true;
              setTitle(task.title);
              event.currentTarget.blur();
            }
          }}
        />
        {marquee && <TitleMarquee text={title} shift={shift} className={styles.marquee} />}
      </div>
    </header>
  );
}
