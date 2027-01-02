import * as Dialog from "@radix-ui/react-dialog";
import { FolderTree, RefreshCw, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { AgentChange } from "../../api/types";
import { DialogContent } from "../../components/DialogContent";
import { ToolbarAction } from "../../components/ToolbarAction";
import { CommentsButton } from "./CommentsPanel";
import { totals } from "./changeText";
import { useDiffLayout } from "./diffLayout";
import { FileCard } from "./FileCard";
import { FileTree } from "./FileTree";
import { buildTree, readingOrder } from "./tree";
import styles from "./FilesView.module.css";
import { collapseReason } from "./initiallyCollapsed";
import { useLineComments, type CommentAnchor } from "./lineComments";
import { LineCounts } from "./LineCounts";
import { usePinnedScroll } from "./usePinnedScroll";
import { useViewed } from "./viewed";

function findCard(cards: Element | null, path: string): Element | undefined {
  return [...(cards?.children ?? [])].find((card) => card.getAttribute("aria-label") === path);
}

function findComment(card: Element | undefined, { side, line }: CommentAnchor) {
  const row = card?.querySelector(`[data-line="${side}:${line}"]`)?.closest('[role="row"]');
  return row?.nextElementSibling?.querySelector("[data-comment]") ?? undefined;
}

// The changed files of a session: a tree to pick from and every diff below
// each other, in the order of the tree.
export function FilesView({
  sessionId,
  changes,
  file,
  onSelect,
  onRefresh,
  refreshing,
  treeBeside,
}: {
  sessionId: string;
  changes: AgentChange[];
  // The path in the URL. It may name a file that did not change.
  file: string | undefined;
  onSelect: (path: string) => void;
  onRefresh: () => void;
  refreshing: boolean;
  // The tree has a column of its own. Otherwise a button opens it.
  treeBeside: boolean;
}) {
  const [layout, setLayout] = useDiffLayout();
  const { isViewed, setViewed } = useViewed(sessionId);
  // What the owner opened or collapsed by hand, which wins over the default.
  const [openByHand, setOpenByHand] = useState<Record<string, boolean>>(
    file === undefined ? {} : { [file]: true },
  );
  const [rendered, setRendered] = useState<Record<string, boolean>>({});
  const hasComments = useLineComments(sessionId).length > 0;
  const [treeOpen, setTreeOpen] = useState(false);
  const files = useMemo(() => readingOrder(buildTree(changes)), [changes]);
  const other = file !== undefined && !changes.some((c) => c.path === file) ? file : undefined;
  const total = totals(changes);
  const viewedCount = files.filter(isViewed).length;

  const cards = useRef<HTMLDivElement>(null);
  const scrollTo = usePinnedScroll(cards);
  // A new object for each pick, so picking the same file again scrolls again.
  const [target, setTarget] = useState<{ path: string; comment?: CommentAnchor } | undefined>(
    file === undefined ? undefined : { path: file },
  );
  useEffect(() => {
    if (target === undefined) return;
    // The comment appears once its file is loaded. Until then it is the card.
    scrollTo(() => {
      const card = findCard(cards.current, target.path);
      return (target.comment && findComment(card, target.comment)) ?? card;
    });
  }, [target, scrollTo]);

  function setOpen(path: string, open: boolean) {
    setOpenByHand((prev) => ({ ...prev, [path]: open }));
  }

  function pick(path: string) {
    setTreeOpen(false);
    setOpen(path, true);
    setTarget({ path });
    onSelect(path);
  }

  function showComment(comment: CommentAnchor) {
    const { path } = comment;
    setRendered((prev) => ({ ...prev, [path]: false }));
    setOpen(path, true);
    setTarget({ path, comment });
    onSelect(path);
  }

  function markViewed(change: AgentChange, viewed: boolean) {
    setViewed(change, viewed);
    // Back to the default: collapsed when viewed, open otherwise.
    setOpenByHand((prev) =>
      Object.fromEntries(Object.entries(prev).filter(([path]) => path !== change.path)),
    );
    // The card collapses. When its top is above the view the reader would end
    // up files further down, so its header is brought back.
    const card = findCard(cards.current, change.path);
    const head = card?.firstElementChild;
    if (card && head && head.getBoundingClientRect().top > card.getBoundingClientRect().top + 2) {
      setTarget({ path: change.path });
    }
  }

  const card = (path: string, change: AgentChange | undefined) => {
    const viewed = change !== undefined && isViewed(change);
    const reason = change === undefined ? null : collapseReason(change);
    return (
      <FileCard
        key={path}
        sessionId={sessionId}
        path={path}
        change={change}
        layout={layout}
        open={openByHand[path] ?? (!viewed && reason === null)}
        closedReason={reason}
        viewed={viewed}
        rendered={rendered[path] ?? false}
        onOpenChange={(open) => setOpen(path, open)}
        onViewedChange={(next) => change && markViewed(change, next)}
        onRenderedChange={(next) => setRendered((prev) => ({ ...prev, [path]: next }))}
      />
    );
  };
  const tree = (
    <FileTree files={files} selected={target?.path} isViewed={isViewed} onSelect={pick} />
  );

  return (
    <div className={styles.view}>
      <div className={styles.bar}>
        {!treeBeside && files.length > 0 && (
          <Dialog.Root open={treeOpen} onOpenChange={setTreeOpen}>
            <Dialog.Trigger className={styles.button}>
              <FolderTree size={14} aria-hidden /> Files
            </Dialog.Trigger>
            <Dialog.Portal>
              <Dialog.Overlay className={styles.overlay} />
              <DialogContent className={styles.sheet} aria-describedby={undefined}>
                <div className={styles.sheetHead}>
                  <Dialog.Title className={styles.sheetTitle}>Files</Dialog.Title>
                  <Dialog.Close className={styles.button} aria-label="Close">
                    <X size={16} aria-hidden />
                  </Dialog.Close>
                </div>
                {tree}
              </DialogContent>
            </Dialog.Portal>
          </Dialog.Root>
        )}
        <span className={styles.summary}>
          <span className={styles.fileCount}>
            {files.length} {files.length === 1 ? "file" : "files"}
          </span>
          {total !== null && <LineCounts {...total} />}
          <span className={styles.progress}>
            {viewedCount}/{files.length} viewed
          </span>
        </span>
        <CommentsButton
          sessionId={sessionId}
          paths={files.map((change) => change.path)}
          className={styles.comments}
          onShow={showComment}
        />
        <span className={styles.switch} role="group" aria-label="Diff layout">
          <button
            type="button"
            aria-pressed={layout === "unified"}
            onClick={() => setLayout("unified")}
          >
            Unified
          </button>
          <button
            type="button"
            aria-pressed={layout === "split"}
            onClick={() => setLayout("split")}
          >
            Split
          </button>
        </span>
        <ToolbarAction label="Refresh">
          <button
            type="button"
            className={styles.button}
            aria-label="Refresh"
            disabled={refreshing}
            onClick={onRefresh}
          >
            <RefreshCw size={14} aria-hidden />
          </button>
        </ToolbarAction>
      </div>
      {files.length > 0 && !hasComments && (
        <p className={styles.hint}>Press a line number to write a comment for the agent.</p>
      )}
      <div className={styles.columns} data-tree-beside={treeBeside || undefined}>
        {treeBeside && files.length > 0 && <div className={styles.side}>{tree}</div>}
        <div ref={cards} className={styles.cards}>
          {other !== undefined && card(other, undefined)}
          {files.map((change) => card(change.path, change))}
        </div>
      </div>
    </div>
  );
}
