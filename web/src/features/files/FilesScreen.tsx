import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  queryKeys,
  useAgentChanges,
  useAgentSession,
  useAgentTree,
  useTask,
} from "../../api/queries";
import { ApiError } from "../../api/client";
import { Skeleton } from "../../components/Skeleton";
import { useViewport } from "../../lib/useViewport";
import { LeftComments } from "./CommentsPanel";
import { FilesView } from "./FilesView";
import styles from "./FilesScreen.module.css";
import viewStyles from "./FilesView.module.css";

// Everything a session changed, on a screen of its own, or every file of its
// worktree. The list of files is decided here and only here: FilesView draws
// the list it is given.
export function FilesScreen({
  prefix,
  sessionId,
  taskId,
  file,
  list,
}: {
  prefix: string;
  sessionId: string;
  // The display ID of the session's task, for the way back.
  taskId: string | undefined;
  file: string | undefined;
  // "all" lists the files that did not change too.
  list: "all" | undefined;
}) {
  const session = useAgentSession(sessionId);
  const finished = session.data?.state === "finished";
  const hasWorktree = session.data !== undefined && !finished;
  const changes = useAgentChanges(sessionId, hasWorktree);
  const tree = useAgentTree(sessionId, hasWorktree && list === "all");
  const viewport = useViewport();
  const navigate = useNavigate();
  const qc = useQueryClient();

  function refresh() {
    void qc.invalidateQueries({ queryKey: queryKeys.agentChanges(sessionId) });
    void qc.invalidateQueries({ queryKey: queryKeys.agentTree(sessionId) });
    // A file with a digest is read again when the new list says it changed.
    void qc.invalidateQueries({
      queryKey: queryKeys.agentFiles(sessionId),
      predicate: (query) => query.queryKey.length === 4 || query.state.status === "error",
    });
  }

  function setSearch(search: { file?: string | undefined; list?: "all" | undefined }) {
    void navigate({
      to: ".",
      search: (prev: Record<string, unknown>) => ({ ...prev, ...search }),
      replace: true,
      resetScroll: false,
    });
  }

  function showChanges() {
    const changed = changes.data?.some((change) => change.path === file) ?? false;
    setSearch({ list: undefined, ...(!changed && { file: undefined }) });
  }

  // The marks and diffs of the whole list come from the changes, so it waits
  // for both.
  const failed =
    list === "all" && tree.isError && tree.data === undefined
      ? listFailure(tree.error)
      : changes.isError && changes.data === undefined
        ? "Could not load the changes."
        : undefined;
  const loaded = changes.data !== undefined && (list !== "all" || tree.data !== undefined);

  return (
    <section className={styles.screen} aria-label="Files changed">
      <div className={styles.header}>
        <h1 className={styles.heading}>Files changed</h1>
        {hasWorktree && (
          <span
            className={`${viewStyles.switch} ${styles.list}`}
            role="group"
            aria-label="Files to list"
          >
            <button type="button" aria-pressed={list === undefined} onClick={showChanges}>
              Changes
            </button>
            <button
              type="button"
              aria-pressed={list === "all"}
              onClick={() => setSearch({ list: "all" })}
            >
              All files
            </button>
          </span>
        )}
        {taskId !== undefined && <TaskTitle id={taskId} />}
        {taskId !== undefined && (
          <Link
            to="/p/$prefix/tasks/$id"
            params={{ prefix, id: taskId }}
            search={{ tab: "agent", session: sessionId }}
            className={styles.back}
          >
            Back to Agent
          </Link>
        )}
      </div>
      {session.isError ? (
        <p role="alert" className={styles.message}>
          {session.error instanceof ApiError && session.error.status === 404
            ? "There is no such session."
            : "Could not load the session."}
        </p>
      ) : finished ? (
        <>
          <p className={styles.message}>
            This session is finished and its worktree is gone, so there is nothing to show. Its pull
            request has the changes.
          </p>
          <LeftComments sessionId={sessionId} />
        </>
      ) : failed !== undefined ? (
        <p role="alert" className={styles.message}>
          {failed}{" "}
          <button type="button" className={styles.retry} onClick={refresh}>
            Retry
          </button>
        </p>
      ) : !loaded ? (
        <Skeleton rows={6} />
      ) : (
        <>
          {list === undefined && changes.data.length === 0 && (
            <p className={styles.message}>No changes yet.</p>
          )}
          {list === "all" && tree.data?.truncated && (
            <p className={styles.message}>The worktree has more files than this list.</p>
          )}
          <FilesView
            // Each list starts at the file of the URL.
            key={list ?? "changes"}
            sessionId={sessionId}
            changes={changes.data}
            paths={list === "all" ? tree.data?.files : undefined}
            file={file}
            onSelect={(path) => setSearch({ file: path })}
            onRefresh={refresh}
            refreshing={changes.isFetching || tree.isFetching}
            treeBeside={viewport === "desktop"}
          />
        </>
      )}
    </section>
  );
}

// The server says why it cannot ask the runner, such as one that is too old.
function listFailure(error: Error): string {
  return error instanceof ApiError && error.status === 503
    ? `Could not list the files: ${error.detail}.`
    : "Could not list the files.";
}

function TaskTitle({ id }: { id: string }) {
  const task = useTask(id).data;
  return (
    <span className={styles.task}>
      {id}
      {task !== undefined && ` ${task.title}`}
    </span>
  );
}
