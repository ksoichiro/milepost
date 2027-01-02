import { Check, ChevronDown, ChevronRight } from "lucide-react";
import { useMemo, useState } from "react";
import { statusText } from "./changeText";
import { buildTree, filterFiles, type TreeFile, type TreeNode } from "./tree";
import styles from "./FileTree.module.css";

// A file without a status (one that did not change) is listed without a mark.
type Listed = TreeFile & { status?: string };

// A filter of one letter can match a whole worktree, and nobody reads that.
const maxMatches = 300;

// Any list of files as a tree. It does not know where the list comes from nor
// what picking a file does.
export function FileTree<T extends Listed>({
  files,
  selected,
  startClosed = false,
  isViewed,
  onSelect,
}: {
  files: T[];
  selected: string | undefined;
  // For a list too long to open at once. What leads to the selected file is
  // open all the same.
  startClosed?: boolean;
  isViewed: (file: T) => boolean;
  onSelect: (path: string) => void;
}) {
  const [filter, setFilter] = useState("");
  // What the owner opened or closed by hand, which wins over the default.
  const [openByHand, setOpenByHand] = useState<Record<string, boolean>>({});
  const filtering = filter.trim() !== "";
  const { tree, more } = useMemo(() => {
    const matches = filterFiles(files, filter);
    const drawn = filtering ? matches.slice(0, maxMatches) : matches;
    return { tree: buildTree(drawn), more: matches.length - drawn.length };
  }, [files, filter, filtering]);

  const list = (nodes: TreeNode<T>[]) => (
    <ul className={styles.list}>
      {nodes.map((node) => {
        if (node.kind === "file") {
          const viewed = isViewed(node.file);
          return (
            <li key={node.path}>
              <button
                type="button"
                className={styles.row}
                title={node.path}
                aria-current={node.path === selected ? "true" : undefined}
                data-viewed={viewed || undefined}
                onClick={() => onSelect(node.path)}
              >
                {node.file.status !== undefined && (
                  <span
                    className={styles.status}
                    data-status={node.file.status}
                    role="img"
                    aria-label={statusText(node.file.status)}
                  >
                    {node.file.status === "?" ? "A" : node.file.status}
                  </span>
                )}
                <span className={styles.name}>{node.name}</span>
                {viewed && <Check size={14} className={styles.check} aria-label="Viewed" />}
              </button>
            </li>
          );
        }
        // A match inside a closed directory would be out of sight.
        const open =
          filtering ||
          (openByHand[node.path] ??
            (!startClosed || (selected?.startsWith(`${node.path}/`) ?? false)));
        const Arrow = open ? ChevronDown : ChevronRight;
        return (
          <li key={node.path}>
            <button
              type="button"
              className={styles.row}
              aria-expanded={open}
              disabled={filtering}
              onClick={() => setOpenByHand((prev) => ({ ...prev, [node.path]: !open }))}
            >
              <Arrow size={14} className={styles.arrow} aria-hidden />
              <span className={styles.name}>{node.name}</span>
            </button>
            {open && list(node.children)}
          </li>
        );
      })}
    </ul>
  );

  return (
    <nav className={styles.tree} aria-label="Files">
      <input
        type="search"
        className={styles.filter}
        placeholder="Filter files"
        aria-label="Filter files"
        value={filter}
        onChange={(event) => setFilter(event.target.value)}
      />
      {tree.length === 0 ? <p className={styles.empty}>No file matches.</p> : list(tree)}
      {more > 0 && (
        <p className={styles.empty}>
          {more} more {more === 1 ? "file matches" : "files match"}.
        </p>
      )}
    </nav>
  );
}
