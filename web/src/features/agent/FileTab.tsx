import { ApiError } from "../../api/client";
import { useAgentFile } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { Markdown } from "../task-detail/Markdown";
import { CodeView } from "./CodeView";
import styles from "./FileTab.module.css";
import { isMarkdownPath } from "./filePaths";

function describeError(error: unknown): string {
  if (error instanceof ApiError && error.status === 404) {
    return "This file is not available. It may not exist, or the worktree was removed.";
  }
  if (error instanceof ApiError && error.status === 422) {
    return "This path cannot be opened.";
  }
  return "Could not load the file.";
}

function formatSize(bytes: number): string {
  return bytes < 1024 ? `${bytes} bytes` : `${(bytes / 1024).toFixed(0)} KB`;
}

// Read-only view of one file of a session's worktree. Markdown is rendered,
// anything else is shown with syntax highlighting, and with its changes against
// the session base when it has any. Not live: it shows the file as it was
// when opened, and opening it again reads it again.
export function FileTab({
  sessionId,
  path,
  onClose,
}: {
  sessionId: string;
  path: string;
  onClose: () => void;
}) {
  const file = useAgentFile(sessionId, path);
  return (
    <section className={styles.tab} aria-label="File">
      <div className={styles.head}>
        <code className={styles.path}>{path}</code>
        <button type="button" className={styles.back} onClick={onClose}>
          Back to Agent
        </button>
      </div>
      <div className={styles.body}>
        {file.isPending ? (
          <Skeleton rows={4} />
        ) : file.isError ? (
          <p className={styles.message}>{describeError(file.error)}</p>
        ) : file.data.kind === "binary" ? (
          <p className={styles.message}>This is a binary file ({formatSize(file.data.size)}).</p>
        ) : file.data.kind === "too_large" ? (
          <p className={styles.message}>
            This file is too large to show here ({formatSize(file.data.size)}).
          </p>
        ) : isMarkdownPath(path) ? (
          <Markdown diagrams>{file.data.content}</Markdown>
        ) : (
          <CodeView
            path={path}
            content={file.data.content}
            change={file.data.change}
            diff={file.data.diff}
          />
        )}
      </div>
    </section>
  );
}
