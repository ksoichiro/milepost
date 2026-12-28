import { ArrowLeft, Copy, FolderInput, Maximize2, Minimize2, Play, X } from "lucide-react";
import { useRef, useState } from "react";
import type { TaskDetail } from "../../api/types";
import { copyTaskId } from "../../lib/launchText";
import { useAutosave } from "../../lib/useAutosave";
import { AGENT_BUSY, FINISH_RUNNING } from "../agent/useAgentStart";
import { RefineButton, RefineWaitNotice } from "../refine/RefineButton";
import { TitleMarquee } from "../../components/TitleMarquee";
import { useTitleOverflow } from "../../lib/marquee";
import styles from "./TaskHeader.module.css";
import { TaskId } from "../../components/TaskId";

type Props = {
  task: TaskDetail;
  // Why an agent session cannot be started, or null. The button is hidden,
  // except for AGENT_BUSY, which shows it disabled.
  agentReason: string | null;
  onStartAgent(): void;
  onSaveTitle(title: string): Promise<void>;
  onSaveSummary(summary: string): Promise<void>;
  onMoveProject(): void;
  onClose(): void;
  // Desktop only: whether the detail fills the page, and the toggle. Without
  // onToggleFullscreen there is no button (below 1024px it is already full).
  fullscreen?: boolean;
  onToggleFullscreen?(): void;
};

export function TaskHeader({
  task,
  agentReason,
  onStartAgent,
  onSaveTitle,
  onSaveSummary,
  onMoveProject,
  onClose,
  fullscreen = false,
  onToggleFullscreen,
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

  // An empty summary is valid: it clears the line on the map.
  const [summary, setSummary] = useState(task.summary);
  const summarySave = useAutosave(summary, (value) => onSaveSummary(value.trim()), {
    baseline: task.summary,
  });
  const revertingSummary = useRef(false);
  const [seenSummary, setSeenSummary] = useState(task.summary);
  if (task.summary !== seenSummary) {
    setSeenSummary(task.summary);
    if (
      (summarySave.status === "idle" || summarySave.status === "saved") &&
      // The server trims, so its echo of what is being typed ("asked ")
      // must not eat the trailing space.
      task.summary !== summary.trim()
    ) {
      setSummary(task.summary);
    }
  }

  return (
    <header className={styles.header}>
      <div className={styles.bar}>
        <button type="button" className={styles.back} aria-label="Back" onClick={onClose}>
          <ArrowLeft size={16} aria-hidden />
        </button>
        <TaskId id={task.display_id} size="lg" />
        <span className={styles.spacer} />
        {(agentReason === null || agentReason === AGENT_BUSY || agentReason === FINISH_RUNNING) && (
          <button
            type="button"
            className={styles.action}
            onClick={onStartAgent}
            disabled={agentReason !== null}
            title={agentReason ?? `Start an agent on ${task.display_id} (shift+a)`}
          >
            <Play size={14} aria-hidden /> Start agent
          </button>
        )}
        <RefineButton task={task} />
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
          onClick={onMoveProject}
          title="Move to another project"
        >
          <FolderInput size={14} aria-hidden /> Move
        </button>
        {onToggleFullscreen && (
          <button
            type="button"
            className={styles.close}
            aria-label="Full screen"
            aria-pressed={fullscreen}
            title={fullscreen ? "Exit full screen (f)" : "Full screen (f)"}
            onClick={onToggleFullscreen}
          >
            {fullscreen ? <Minimize2 size={16} aria-hidden /> : <Maximize2 size={16} aria-hidden />}
          </button>
        )}
        <button type="button" className={styles.close} aria-label="Close" onClick={onClose}>
          <X size={16} aria-hidden />
        </button>
      </div>
      <RefineWaitNotice task={task} />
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
      <input
        className={styles.summary}
        aria-label="Summary"
        maxLength={200}
        placeholder="One line for the map: who was asked what, or what was decided and why"
        value={summary}
        onChange={(event) => setSummary(event.target.value.replace(/[\r\n]+/g, " "))}
        onBlur={() => {
          if (revertingSummary.current) {
            revertingSummary.current = false;
            return;
          }
          void summarySave.flush();
        }}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing || event.defaultPrevented) return;
          if (event.key === "Enter") event.currentTarget.blur();
          else if (event.key === "Escape") {
            event.preventDefault();
            event.stopPropagation();
            revertingSummary.current = true;
            setSummary(task.summary);
            event.currentTarget.blur();
          }
        }}
      />
    </header>
  );
}
