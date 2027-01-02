import { Files } from "lucide-react";
import { ToolbarAction } from "../../components/ToolbarAction";
import * as Popover from "@radix-ui/react-popover";
import { Link } from "@tanstack/react-router";
import type { AgentChange } from "../../api/types";
import type { ReactNode } from "react";
import styles from "./AgentToolbar.module.css";
import { useOpenFile, type FileOpener } from "./openFile";

export function ChangesPopover({ changes }: { changes: AgentChange[] }) {
  const opener = useOpenFile();
  const screen = opener?.changes;
  return (
    <Popover.Root>
      <ToolbarAction label={`Changes (${changes.length})`}>
        <Popover.Trigger className={styles.button} aria-label={`Changes (${changes.length})`}>
          <Files size={14} aria-hidden /> <span>{changes.length}</span>
        </Popover.Trigger>
      </ToolbarAction>
      <Popover.Portal>
        <Popover.Content className={styles.popover} align="start" sideOffset={4}>
          {screen !== undefined && (
            <div className={styles.viewLinks}>
              {changes.length > 0 && (
                <ChangesLink screen={screen} className={styles.viewAll}>
                  View all changes
                </ChangesLink>
              )}
              <ChangesLink screen={screen} list="all" className={styles.viewAll}>
                Browse all files
              </ChangesLink>
            </div>
          )}
          {changes.length === 0 ? (
            <p className={styles.empty}>No changes yet.</p>
          ) : (
            <>
              <ul className={styles.changes}>
                {changes.map((change) => (
                  <li key={change.path} className={styles.change}>
                    <span className={styles.status} aria-label={`Status ${change.status}`}>
                      {change.status}
                    </span>
                    {screen !== undefined ? (
                      <ChangesLink screen={screen} file={change.path} className={styles.pathLink}>
                        <code className={styles.path}>{change.path}</code>
                      </ChangesLink>
                    ) : opener === undefined ? (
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
            </>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

// Opens the files changed screen, at one file when given. With list "all" it
// has the files that did not change too.
export function ChangesLink({
  screen,
  file,
  list,
  className,
  children,
}: {
  screen: NonNullable<FileOpener["changes"]>;
  file?: string;
  list?: "all";
  className?: string;
  children: ReactNode;
}) {
  return (
    <Link
      to="/p/$prefix/files/$sessionId"
      params={{ prefix: screen.prefix, sessionId: screen.sessionId }}
      search={{
        task: screen.taskId,
        ...(file !== undefined && { file }),
        ...(list !== undefined && { list }),
      }}
      className={className}
    >
      {children}
    </Link>
  );
}
