import { useAgentFile } from "../../api/queries";
import { ChangesLink } from "./ChangesPopover";
import { FileBody } from "./FileBody";
import styles from "./FileTab.module.css";
import { isMarkdownPath } from "./filePaths";
import type { FileOpener } from "./openFile";

// Read-only view of one file of a session's worktree. Markdown is rendered,
// anything else is shown with syntax highlighting, and with its changes against
// the session base when it has any. Not live: it shows the file as it was
// when opened, and opening it again reads it again.
export function FileTab({
  sessionId,
  path,
  onClose,
  changes,
}: {
  sessionId: string;
  path: string;
  onClose: () => void;
  // Where the screen with every change of the session is.
  changes?: FileOpener["changes"];
}) {
  const file = useAgentFile(sessionId, path);
  return (
    <section className={styles.tab} aria-label="File">
      <div className={styles.head}>
        <code className={styles.path}>{path}</code>
        {changes !== undefined && (
          <ChangesLink screen={changes} className={styles.back}>
            All changes
          </ChangesLink>
        )}
        <button type="button" className={styles.back} onClick={onClose}>
          Back to Agent
        </button>
      </div>
      <div className={styles.body}>
        {/* A deleted file has no document to render, only the lines it had. */}
        <FileBody
          file={file}
          path={path}
          view={{ as: isMarkdownPath(path) && file.data?.change !== "D" ? "rendered" : "whole" }}
        />
      </div>
    </section>
  );
}
