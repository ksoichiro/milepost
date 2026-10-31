import * as Popover from "@radix-ui/react-popover";
import type { AgentChange } from "../../api/types";
import styles from "./AgentToolbar.module.css";

export function ChangesPopover({ changes }: { changes: AgentChange[] }) {
  return (
    <Popover.Root>
      <Popover.Trigger className={styles.button}>Changes ({changes.length})</Popover.Trigger>
      <Popover.Portal>
        <Popover.Content className={styles.popover} align="start" sideOffset={4}>
          {changes.length === 0 ? (
            <p className={styles.empty}>No changes yet.</p>
          ) : (
            <ul className={styles.changes}>
              {changes.map((change) => (
                <li key={change.path} className={styles.change}>
                  <span className={styles.status} aria-label={`Status ${change.status}`}>
                    {change.status}
                  </span>
                  <code className={styles.path}>{change.path}</code>
                </li>
              ))}
            </ul>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
