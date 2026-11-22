import { Files } from "lucide-react";
import { ToolbarAction } from "../../components/ToolbarAction";
import * as Popover from "@radix-ui/react-popover";
import type { AgentChange } from "../../api/types";
import styles from "./AgentToolbar.module.css";
import { useOpenFile } from "./openFile";

export function ChangesPopover({ changes }: { changes: AgentChange[] }) {
  const opener = useOpenFile();
  return (
    <Popover.Root>
      <ToolbarAction label={`Changes (${changes.length})`}>
        <Popover.Trigger className={styles.button} aria-label={`Changes (${changes.length})`}>
          <Files size={14} aria-hidden /> <span>{changes.length}</span>
        </Popover.Trigger>
      </ToolbarAction>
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
                  {opener === undefined ? (
                    <code className={styles.path}>{change.path}</code>
                  ) : change.status === "D" ? (
                    <code className={styles.path} title="Deleted, so there is nothing to open">
                      {change.path} (deleted)
                    </code>
                  ) : (
                    <button
                      type="button"
                      className={styles.pathLink}
                      onClick={() => opener.open(change.path)}
                    >
                      <code className={styles.path}>{change.path}</code>
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
