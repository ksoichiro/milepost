import { useRef } from "react";
import { ApiError } from "../../api/client";
import type { useAgentFile } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { Markdown } from "../task-detail/Markdown";
import { ImageThumb } from "./AgentImage";
import { CodeView } from "./CodeView";
import type { LineNotes } from "./HunkView";
import { missingNewline, parseDiff, type DiffLayout } from "./diffLines";
import styles from "./FileBody.module.css";

// How a file is drawn. It does not depend on where the file was picked:
// "whole" and "rendered" work for a file that did not change too.
export type FileView = { as: "whole" } | { as: "rendered" } | { as: "diff"; layout: DiffLayout };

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

// The file API carries a worktree image as base64, so it needs no second
// request and the bearer token is not an issue for an <img>.
function FileImage({
  mediaType,
  content,
  path,
}: {
  mediaType: string;
  content: string;
  path: string;
}) {
  const box = useRef<HTMLDivElement>(null);
  return (
    <ImageThumb boxRef={box} url={`data:${mediaType};base64,${content}`} size="reply" alt={path} />
  );
}

// Why a changed text file has no lines to show, or null when it has some.
function nothingToShow(change: string, content: string, diff: string): string | null {
  if (change === "") return "This file no longer has changes.";
  if (change === "?") return content === "" ? "This file is empty." : null;
  if (diff === "") {
    return "The earlier version of this file is too large to compare.";
  }
  if (parseDiff(diff).length > 0) return null;
  if (change === "R") return "Renamed without changes.";
  if (change === "A" || change === "D") return "This file is empty.";
  return "No lines changed. Only the file mode did.";
}

export function FileBody({
  file,
  path,
  view,
  notes,
}: {
  file: ReturnType<typeof useAgentFile>;
  path: string;
  view: FileView;
  // What stands below single lines of a diff.
  notes?: LineNotes | undefined;
}) {
  if (file.isPending) return <Skeleton rows={4} />;
  // A failed re-read keeps what was read before.
  if (file.data === undefined) {
    return <p className={styles.message}>{describeError(file.error)}</p>;
  }
  const { kind, size, content, change, diff, media_type: mediaType } = file.data;
  if (kind === "binary") {
    return <p className={styles.message}>This is a binary file ({formatSize(size)}).</p>;
  }
  if (kind === "image") return <FileImage mediaType={mediaType} content={content} path={path} />;
  if (kind === "too_large") {
    return (
      <p className={styles.message}>This file is too large to show here ({formatSize(size)}).</p>
    );
  }
  if (view.as === "rendered") return <Markdown diagrams>{content}</Markdown>;
  if (view.as === "whole") {
    return <CodeView path={path} content={content} change={change} diff={diff} />;
  }
  const reason = nothingToShow(change, content, diff);
  if (reason !== null) return <p className={styles.message}>{reason}</p>;
  const noNewline = missingNewline(diff);
  return (
    <>
      <CodeView
        path={path}
        content={content}
        change={change}
        diff={diff}
        hunks={view.layout}
        notes={notes}
      />
      {noNewline !== null && (
        <p className={styles.note}>
          {noNewline === "old"
            ? "A newline was added at the end of the file."
            : "The newline at the end of the file was removed."}
        </p>
      )}
    </>
  );
}
