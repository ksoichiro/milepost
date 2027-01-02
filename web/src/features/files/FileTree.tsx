import { Check, ChevronDown, ChevronRight } from "lucide-react";
import { useMemo, useState } from "react";
import { statusText } from "./changeText";
import { buildTree, filterFiles, type TreeFile, type TreeNode } from "./tree";
import styles from "./FileTree.module.css";

// A file without a status (one that did not change) is listed without a mark.
type Listed = TreeFile & { status?: string };

// Any list of files as a tree. It does not know where the list comes from nor
// what picking a file does.
export function FileTree<T extends Listed>({
  files,
  selected,
  isViewed,
  onSelect,
}: {
  files: T[];
  selected: string | undefined;
  isViewed: (file: T) => boolean;
  onSelect: (path: string) => void;
}) {
  const [filter, setFilter] = useState("");
  const [closed, setClosed] = useState<string[]>([]);
  const tree = useMemo(() => buildTree(filterFiles(files, filter)), [files, filter]);
  const filtering = filter.trim() !== "";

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
        const open = filtering || !closed.includes(node.path);
        const Arrow = open ? ChevronDown : ChevronRight;
        return (
          <li key={node.path}>
            <button
              type="button"
              className={styles.row}
              aria-expanded={open}
              disabled={filtering}
              onClick={() =>
                setClosed(open ? [...closed, node.path] : closed.filter((p) => p !== node.path))
              }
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
    </nav>
  );
}
