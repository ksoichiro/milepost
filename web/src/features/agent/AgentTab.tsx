import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo, useState } from "react";
import { queryKeys, useTask } from "../../api/queries";
import styles from "./AgentTab.module.css";
import { AgentToolbar } from "./AgentToolbar";
import { AutoCloseLine } from "./AutoCloseLine";
import { Conversation } from "./Conversation";
import { FinishFailedBanner } from "./FinishFailedBanner";
import { OpenFileProvider } from "./openFile";

// `requested` is the session ID from the URL (a link from the pull request
// list, or a fresh start). The select overrides it until the URL asks again.
export function AgentTab({
  taskId,
  prefix,
  requested,
  onOpenFile,
}: {
  taskId: string;
  // The project in the URL, for the link to the files changed screen.
  prefix?: string;
  requested?: string;
  // Opens a worktree file of the given session in the File tab.
  onOpenFile?: (path: string, sessionId: string) => void;
}) {
  const task = useTask(taskId).data;
  const sessions = task?.agent_sessions ?? [];
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const [seenRequest, setSeenRequest] = useState(requested);
  if (seenRequest !== requested) {
    setSeenRequest(requested);
    setPicked(undefined);
  }
  const qc = useQueryClient();
  // The list badge comes from the task list; see Conversation.
  const refreshTasks = useCallback(() => {
    void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
    void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
    void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
  }, [qc, taskId]);
  const newest = [...sessions].sort((a, b) => b.created_at.localeCompare(a.created_at))[0];
  // A requested session that is not in the task yet (the task is still being
  // refetched after a start) falls back to the newest.
  const shown = sessions.find((candidate) => candidate.id === (picked ?? requested)) ?? newest;
  const opener = useMemo(
    () =>
      onOpenFile !== undefined && shown !== undefined && shown.kind !== "chat"
        ? {
            open: (path: string) => onOpenFile(path, shown.id),
            worktree: shown.worktree_path,
            changes: prefix === undefined ? undefined : { prefix, taskId, sessionId: shown.id },
          }
        : undefined,
    [onOpenFile, prefix, shown, taskId],
  );
  return (
    <OpenFileProvider value={opener}>
      <section className={styles.tab} aria-label="Agent" data-task-id={taskId}>
        <FinishFailedBanner taskId={taskId} sessions={sessions} />
        <AutoCloseLine taskId={taskId} sessions={sessions} />
        {shown?.state === "failed" && shown.state_detail !== "" && (
          // The start toast is gone by the time the owner opens this tab, so the
          // reason is kept on screen.
          <div className={styles.failure} role="alert">
            Session failed: {shown.state_detail}
          </div>
        )}
        {shown === undefined ? (
          <p className={styles.message}>No agent session yet.</p>
        ) : (
          <Conversation
            key={shown.id}
            initial={shown}
            toolbar={(live, question) => (
              <AgentToolbar
                taskId={taskId}
                sessions={sessions}
                session={live}
                question={question}
                onSelect={setPicked}
              />
            )}
            onStateChange={refreshTasks}
          />
        )}
      </section>
    </OpenFileProvider>
  );
}
