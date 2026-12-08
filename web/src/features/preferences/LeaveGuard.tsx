import { useBlocker } from "@tanstack/react-router";
import styles from "./PreferencesScreen.module.css";
import { hasUnsavedServerChanges } from "./unsaved";

// Server settings are saved with a button, not as you type. Leaving with an
// edit still in a field would lose it silently, so ask. Both ways out stay
// open: the edit may be one the owner no longer wants.
export function LeaveGuard() {
  const blocker = useBlocker({
    // Moving between sections of this screen (a hash change) keeps the form.
    shouldBlockFn: ({ current, next }) =>
      current.pathname !== next.pathname && hasUnsavedServerChanges(),
    // Closing or reloading the tab asks through the browser's own prompt.
    enableBeforeUnload: () => hasUnsavedServerChanges(),
    withResolver: true,
  });
  if (blocker.status !== "blocked") return null;

  return (
    <div className={styles.leaveBackdrop}>
      <div
        className={styles.leaveDialog}
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="leave-title"
        aria-describedby="leave-text"
      >
        <strong id="leave-title">Unsaved changes</strong>
        <span id="leave-text">
          Some server settings were changed but not saved. Leaving discards them.
        </span>
        <div className={styles.leaveActions}>
          <button type="button" className={styles.saveButton} onClick={blocker.reset} autoFocus>
            Stay
          </button>
          <button
            type="button"
            className={`${styles.button} ${styles.danger}`}
            onClick={blocker.proceed}
          >
            Leave
          </button>
        </div>
      </div>
    </div>
  );
}
