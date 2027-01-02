import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { queryKeys, useAgentChanges, useAgentSession, useTask } from "../../api/queries";
import { ApiError } from "../../api/client";
import { Skeleton } from "../../components/Skeleton";
import { useViewport } from "../../lib/useViewport";
import { LeftComments } from "./CommentsPanel";
import { FilesView } from "./FilesView";
import styles from "./FilesScreen.module.css";

// Everything a session changed, on a screen of its own. The list of files is
// decided here and only here: FilesView draws the list it is given.
export function FilesScreen({
  prefix,
  sessionId,
  taskId,
  file,
}: {
  prefix: string;
  sessionId: string;
  // The display ID of the session's task, for the way back.
  taskId: string | undefined;
  file: string | undefined;
}) {
  const session = useAgentSession(sessionId);
  const finished = session.data?.state === "finished";
  const changes = useAgentChanges(sessionId, session.data !== undefined && !finished);
  const viewport = useViewport();
  const navigate = useNavigate();
  const qc = useQueryClient();

  function refresh() {
    void qc.invalidateQueries({ queryKey: queryKeys.agentChanges(sessionId) });
    // A file with a digest is read again when the new list says it changed.
    void qc.invalidateQueries({
      queryKey: queryKeys.agentFiles(sessionId),
      predicate: (query) => query.queryKey.length === 4 || query.state.status === "error",
    });
  }

  function select(path: string) {
    void navigate({
      to: ".",
      search: (prev: Record<string, unknown>) => ({ ...prev, file: path }),
      replace: true,
      resetScroll: false,
    });
  }

  return (
    <section className={styles.screen} aria-label="Files changed">
      <div className={styles.header}>
        <h1 className={styles.heading}>Files changed</h1>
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
      ) : changes.data === undefined ? (
        changes.isError ? (
          <p role="alert" className={styles.message}>
            Could not load the changes.{" "}
            <button type="button" className={styles.retry} onClick={refresh}>
              Retry
            </button>
          </p>
        ) : (
          <Skeleton rows={6} />
        )
      ) : (
        <>
          {changes.data.length === 0 && <p className={styles.message}>No changes yet.</p>}
          <FilesView
            sessionId={sessionId}
            changes={changes.data}
            file={file}
            onSelect={select}
            onRefresh={refresh}
            refreshing={changes.isFetching}
            treeBeside={viewport === "desktop"}
          />
        </>
      )}
    </section>
  );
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
