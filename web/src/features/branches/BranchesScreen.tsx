import { Link } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import { useProjectBranches, useProjects } from "../../api/queries";
import type { BranchBase, ProjectBranch } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { baseOf } from "../../lib/branchBase";
import { relativeTime } from "../../lib/relativeTime";
import { MergedView } from "./MergedView";
import { BranchGraphView } from "./BranchGraphView";
import { MergeReviewLink } from "./MergeReviewLink";
import { shortSha, stageLabels } from "./branchText";
import { TaskLink } from "./TaskLink";
import styles from "./BranchesScreen.module.css";

function BaseText({ prefix, base }: { prefix: string; base: BranchBase | null }) {
  if (base === null) return null;
  const ids = base.task_ids ?? [];
  return (
    <span>
      from <span className={styles.mono}>{base.branch}</span>
      {ids.length > 0 && (
        <>
          {" ("}
          {ids.map((id, index) => (
            <span key={id}>
              {index > 0 && ", "}
              <TaskLink prefix={prefix} id={id} />
            </span>
          ))}
          {")"}
        </>
      )}
      {base.commit !== "" && <> at {shortSha(base.commit)}</>}
    </span>
  );
}

function Row({
  prefix,
  branch,
  highlighted,
}: {
  prefix: string;
  branch: ProjectBranch;
  highlighted: boolean;
}) {
  const ref = useRef<HTMLLIElement>(null);
  useEffect(() => {
    // jsdom has no scrollIntoView.
    if (highlighted) ref.current?.scrollIntoView?.({ block: "center" });
  }, [highlighted]);
  const tasks = branch.tasks ?? [];
  const base = baseOf(branch);
  const merge = branch.merge;
  return (
    <li
      ref={ref}
      className={styles.row}
      data-highlighted={highlighted ? "true" : undefined}
      aria-current={highlighted ? "true" : undefined}
      aria-label={`Branch ${branch.name}`}
    >
      <div className={styles.head}>
        <span className={styles.name}>{branch.name}</span>
        {merge.known ? (
          <span className={styles.badge} data-stage={merge.stage}>
            {stageLabels[merge.stage] ?? merge.stage}
          </span>
        ) : (
          <span className={styles.hint} title={merge.error}>
            {merge.error || "Merge state unknown"}
          </span>
        )}
        {!branch.exists && (
          <span
            className={styles.badge}
            data-stage="deleted"
            title="The git branch no longer exists"
          >
            Deleted
          </span>
        )}
        {merge.merge_commit !== "" && merge.stage !== "branch" && (
          <span className={styles.sha}>merge {shortSha(merge.merge_commit)}</span>
        )}
        <MergeReviewLink prefix={prefix} merge={merge} />
        <span className={styles.spacer} />
        {branch.committed_at !== null && (
          <time
            className={styles.hint}
            dateTime={branch.committed_at}
            title={new Date(branch.committed_at).toLocaleString()}
          >
            {relativeTime(branch.committed_at)}
          </time>
        )}
      </div>
      <div className={styles.meta}>
        {branch.tip !== "" && <span className={styles.sha}>{shortSha(branch.tip)}</span>}
        {branch.subject !== "" && <span className={styles.subject}>{branch.subject}</span>}
      </div>
      <div className={styles.meta}>
        {tasks.length === 0 ? (
          <span className={styles.hint}>No task</span>
        ) : (
          tasks.map((task) => (
            <span key={task.record_id}>
              <TaskLink prefix={prefix} id={task.display_id} /> {task.title}
            </span>
          ))
        )}
      </div>
      {(base !== null || branch.worktree !== "") && (
        <div className={styles.meta}>
          <BaseText prefix={prefix} base={base} />
          {branch.worktree !== "" && (
            <span>
              worktree <span className={styles.mono}>{branch.worktree}</span>
            </span>
          )}
        </div>
      )}
    </li>
  );
}

// Calls onNear while the sentinel is within reach of the viewport. The
// observer is created again after each page, so a sentinel that is still in
// view after the page arrived asks for the next one. Without
// IntersectionObserver (old browsers, jsdom) every page loads at once.
function useLoadMore(enabled: boolean, pages: number, onNear: () => void) {
  const ref = useRef<HTMLLIElement>(null);
  const callback = useRef(onNear);
  useEffect(() => {
    callback.current = onNear;
  });
  useEffect(() => {
    if (!enabled) return;
    if (typeof IntersectionObserver === "undefined") {
      callback.current();
      return;
    }
    const el = ref.current;
    if (el === null) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) callback.current();
      },
      { rootMargin: "200px" },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [enabled, pages]);
  return ref;
}

// The router marks the active link with aria-current; without an exact search
// match the List link (no view) would count as active on the graph too.
const exactSearch = { exact: true, includeSearch: true } as const;

function ViewSwitch({
  prefix,
  highlight,
  view,
  mergedReview,
}: {
  prefix: string;
  highlight?: string;
  view: BranchesView;
  mergedReview: boolean;
}) {
  const branch = highlight === undefined ? {} : { branch: highlight };
  return (
    <div className={styles.switch} role="group" aria-label="View">
      <Link
        to="/p/$prefix/branches"
        params={{ prefix }}
        search={branch}
        aria-current={view === "list" ? "page" : undefined}
        data-selected={view === "list" || undefined}
        className={styles.switchButton}
        activeOptions={exactSearch}
      >
        List
      </Link>
      <Link
        to="/p/$prefix/branches"
        params={{ prefix }}
        search={{ ...branch, view: "graph" }}
        aria-current={view === "graph" ? "page" : undefined}
        data-selected={view === "graph" || undefined}
        className={styles.switchButton}
        activeOptions={exactSearch}
      >
        Graph
      </Link>
      {mergedReview && (
        <Link
          to="/p/$prefix/branches"
          params={{ prefix }}
          search={{ ...branch, view: "merged" }}
          aria-current={view === "merged" ? "page" : undefined}
          data-selected={view === "merged" || undefined}
          className={styles.switchButton}
          activeOptions={exactSearch}
        >
          Merged
        </Link>
      )}
    </div>
  );
}

export type BranchesView = "list" | "graph" | "merged";

export function BranchesScreen({
  prefix,
  highlight,
  view = "list",
}: {
  prefix: string;
  highlight?: string;
  view?: BranchesView;
}) {
  const project = (useProjects().data ?? []).find((p) => p.prefix === prefix);
  const mergedReview = project?.merged_review_enabled ?? true;
  return (
    <section className={styles.screen}>
      <div className={styles.header}>
        <h1 className={styles.heading}>Branches</h1>
        <ViewSwitch prefix={prefix} highlight={highlight} view={view} mergedReview={mergedReview} />
      </div>
      {view === "merged" && mergedReview ? (
        <MergedView prefix={prefix} />
      ) : view === "graph" ? (
        <BranchGraphView prefix={prefix} highlight={highlight} />
      ) : (
        <BranchList prefix={prefix} highlight={highlight} />
      )}
    </section>
  );
}

function BranchList({ prefix, highlight }: { prefix: string; highlight?: string }) {
  const query = useProjectBranches(prefix);
  const { data, hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } = query;
  const rows = (data?.pages ?? []).flatMap((page) => page.branches ?? []);
  // A branch the task page linked to may sit on a later page: keep loading
  // until it shows up, so it can be highlighted and scrolled to.
  const seeking = highlight !== undefined && !rows.some((b) => b.name === highlight);
  const canLoad = hasNextPage && !isFetchingNextPage && !isFetchNextPageError;
  const sentinel = useLoadMore(canLoad, data?.pages.length ?? 0, () => void fetchNextPage());
  useEffect(() => {
    if (seeking && canLoad) void fetchNextPage();
  }, [seeking, canLoad, fetchNextPage]);

  if (data === undefined) {
    return query.isPending ? <Skeleton rows={4} /> : <p role="alert">Could not load branches.</p>;
  }

  const repoPath = data.pages[0]?.repo_path ?? "";
  const errors = [...new Set(data.pages.map((page) => page.error ?? "").filter((e) => e !== ""))];
  return (
    <>
      <p className={styles.hint}>
        {repoPath !== "" ? <span className={styles.mono}>{repoPath}</span> : "No repo path"}
        {
          " · Local branches, newest first. Squash, rebase and fast-forward merges are not detected and stay at Branch."
        }
      </p>
      {errors.map((error) => (
        <p key={error} role="status" className={styles.error}>
          {error}
        </p>
      ))}
      {rows.length === 0 ? (
        // With an error, whether there are branches is not known.
        errors.length === 0 && <p className={styles.empty}>No branches.</p>
      ) : (
        <ul className={styles.list} aria-label="Branches">
          {rows.map((branch) => (
            <Row
              key={branch.name}
              prefix={prefix}
              branch={branch}
              highlighted={branch.name === highlight}
            />
          ))}
          {hasNextPage && (
            <li ref={sentinel} className={styles.hint} aria-label="Loading more branches">
              {isFetchNextPageError ? (
                <button
                  type="button"
                  className={styles.button}
                  onClick={() => void fetchNextPage()}
                >
                  Could not load more. Retry
                </button>
              ) : (
                "Loading more…"
              )}
            </li>
          )}
        </ul>
      )}
    </>
  );
}
