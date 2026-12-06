import styles from "./EmptyTasks.module.css";

export type EmptyReason = {
  // The query box has text, so the filter is the likely cause.
  filtered: boolean;
  // Finished tasks the list leaves out, by a count of the same filter.
  hiddenFinished: number;
  // An AI search limits the list to its picks.
  aiPicks: boolean;
  // A phone has no `c` key, so it gets a button instead of the hint.
  phone: boolean;
};

type Props = EmptyReason & {
  onClearFilter(): void;
  onShowFinished(): void;
  onCloseAI(): void;
  onNewTask(): void;
};

// The explanation under an empty task list: why it is empty and what to do
// next, since the three causes need different actions.
export function EmptyTasks(props: Props) {
  const { filtered, hiddenFinished, aiPicks, phone } = props;
  let message: string;
  if (aiPicks) message = "The AI search picked no task in this list.";
  else if (filtered) message = "No tasks match this filter.";
  else if (hiddenFinished > 0) message = "No open tasks.";
  else message = "No tasks yet.";
  return (
    <div className={styles.empty}>
      <p className={styles.message}>{message}</p>
      <div className={styles.actions}>
        {aiPicks && (
          <button type="button" className={styles.action} onClick={props.onCloseAI}>
            Close AI search
          </button>
        )}
        {!aiPicks && filtered && (
          <button type="button" className={styles.action} onClick={props.onClearFilter}>
            Clear filter
          </button>
        )}
        {!aiPicks && hiddenFinished > 0 && (
          <button type="button" className={styles.action} onClick={props.onShowFinished}>
            Show finished ({hiddenFinished})
          </button>
        )}
        {!aiPicks && !filtered && hiddenFinished === 0 && phone && (
          <button type="button" className={styles.action} onClick={props.onNewTask}>
            New task
          </button>
        )}
      </div>
      {!aiPicks && !filtered && hiddenFinished === 0 && !phone && (
        <p className={styles.hint}>
          Press <kbd>c</kbd> to create one.
        </p>
      )}
    </div>
  );
}
