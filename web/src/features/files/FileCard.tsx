import { ChevronDown, ChevronRight } from "lucide-react";
import { useAgentFile } from "../../api/queries";
import type { AgentChange } from "../../api/types";
import type { DiffLayout } from "../agent/diffLines";
import { FileBody, type FileView } from "../agent/FileBody";
import { isMarkdownPath } from "../agent/filePaths";
import { useNearViewport } from "../agent/useNearViewport";
import { statusText } from "./changeText";
import { useLineNotes } from "./useLineNotes";
import { LineCounts } from "./LineCounts";
import styles from "./FilesView.module.css";

// One file. Without a change it is a file the list does not have, drawn whole.
export function FileCard({
  sessionId,
  path,
  change,
  layout,
  open,
  closedReason,
  viewed,
  rendered,
  onOpenChange,
  onViewedChange,
  onRenderedChange,
}: {
  sessionId: string;
  path: string;
  change: AgentChange | undefined;
  layout: DiffLayout;
  open: boolean;
  closedReason: string | null;
  viewed: boolean;
  // Whether a Markdown file is shown as the document instead of its diff.
  rendered: boolean;
  onOpenChange: (open: boolean) => void;
  onViewedChange: (viewed: boolean) => void;
  onRenderedChange: (rendered: boolean) => void;
}) {
  // A deleted document has no text to render, only the lines it had.
  const canRender = change !== undefined && change.status !== "D" && isMarkdownPath(path);
  const view: FileView =
    change === undefined
      ? { as: isMarkdownPath(path) ? "rendered" : "whole" }
      : canRender && rendered
        ? { as: "rendered" }
        : { as: "diff", layout };
  const Arrow = open ? ChevronDown : ChevronRight;
  return (
    <section className={styles.card} aria-label={path}>
      <div className={styles.cardHead} data-open={open || undefined}>
        <button
          type="button"
          className={styles.arrow}
          aria-expanded={open}
          aria-label={open ? `Collapse ${path}` : `Expand ${path}`}
          onClick={() => onOpenChange(!open)}
        >
          <Arrow size={16} aria-hidden />
        </button>
        <h2 className={styles.path}>
          {change?.old_path !== undefined && (
            <>
              <span className={styles.oldPath}>{change.old_path}</span> →{" "}
            </>
          )}
          {path}
        </h2>
        <span className={styles.cardInfo}>
          {change?.status !== "M" && (
            <span className={styles.badge}>{statusText(change?.status ?? "")}</span>
          )}
          <LineCounts additions={change?.additions} deletions={change?.deletions} />
        </span>
        <span className={styles.cardActions}>
          {canRender && open && (
            <span className={styles.switch} role="group" aria-label={`View of ${path}`}>
              <button
                type="button"
                aria-pressed={!rendered}
                onClick={() => onRenderedChange(false)}
              >
                Diff
              </button>
              <button type="button" aria-pressed={rendered} onClick={() => onRenderedChange(true)}>
                Rendered
              </button>
            </span>
          )}
          {change !== undefined && (
            <label className={styles.viewed}>
              <input
                type="checkbox"
                checked={viewed}
                onChange={(event) => onViewedChange(event.target.checked)}
              />
              Viewed
            </label>
          )}
        </span>
      </div>
      {open ? (
        <CardBody
          sessionId={sessionId}
          path={path}
          change={change}
          view={view}
          padded={view.as !== "diff"}
        />
      ) : (
        closedReason !== null &&
        !viewed && (
          <p className={styles.reason}>
            {closedReason}{" "}
            <button type="button" className={styles.show} onClick={() => onOpenChange(true)}>
              Show
            </button>
          </p>
        )
      )}
    </section>
  );
}

// Mounted while the card is open, so a collapsed file is never read.
function CardBody({
  sessionId,
  path,
  change,
  view,
  padded,
}: {
  sessionId: string;
  path: string;
  change: AgentChange | undefined;
  view: FileView;
  padded: boolean;
}) {
  const [ref, near] = useNearViewport();
  const notes = useLineNotes(sessionId, path, ref);
  const file = useAgentFile(sessionId, path, { digest: change?.digest, enabled: near });
  // About the height the diff will have, so the scroll bar and the files below
  // do not jump much when it arrives.
  const lines = Math.min((change?.additions ?? 0) + (change?.deletions ?? 0) + 8, 60);
  return (
    <div
      ref={ref}
      className={styles.cardBody}
      data-padded={padded || file.data === undefined || file.data.kind !== "text" || undefined}
      style={file.isPending ? { minHeight: `${lines * 1.5}em` } : undefined}
    >
      <FileBody file={file} path={path} view={view} notes={notes} />
    </div>
  );
}
