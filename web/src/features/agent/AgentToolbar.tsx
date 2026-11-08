import { useState } from "react";
import {
  useAgentChanges,
  useAgentSession,
  useAgentStatus,
  useRunningFinish,
  useTask,
} from "../../api/queries";
import type { AgentSession } from "../../api/types";
import { copyText } from "../../lib/clipboard";
import { useOnline } from "../../lib/online";
import { AgentJobs } from "./AgentJobs";
import { ChangesPopover } from "./ChangesPopover";
import { FinishDialog } from "./FinishDialog";
import { MergeDialog } from "./MergeDialog";
import { FINISH_RUNNING, START_RUNNING } from "./useAgentStart";
import { stateLabel } from "./stateLabel";
import styles from "./AgentToolbar.module.css";
import { formatDateTime } from "../../lib/dateTime";
import { ButtonIcon } from "../../components/ButtonIcon";
import { GitMerge } from "lucide-react";

const MERGE_HINT = "Merge pull requests (keep sessions)";

type Props = {
  taskId: string;
  // Every session of the task: the select lists them, and Merge and finish
  // is offered while any of them is not finished.
  sessions: AgentSession[];
  // The shown session, as fresh as the stream has it.
  session: AgentSession;
  // The pending request is an AskUserQuestion, so requires_action reads
  // "Question" rather than "Approval needed".
  question?: boolean;
  onSelect(id: string): void;
};

function startedAt(session: AgentSession): string {
  return formatDateTime(new Date(session.created_at));
}

export function AgentToolbar({ taskId, sessions, session, question = false, onSelect }: Props) {
  const online = useOnline();
  const status = useAgentStatus();
  const [finishing, setFinishing] = useState(false);
  const [merging, setMerging] = useState(false);
  const finished = session.state === "finished";
  // The session response carries preview_url; the tab refetches it when a
  // turn ends, so a preview the agent started shows up without a reload.
  const fetched = useAgentSession(session.id).data;
  const previewUrl = fetched?.preview_url ?? session.preview_url;
  const changes = useAgentChanges(session.id, !finished);
  // Actions that run commands are hidden offline and while the server
  // reports agent sessions unavailable.
  const canRun = online && status.data?.available !== false;
  // Finishing runs gh and git, not claude: it needs only the token.
  const canMerge = online && status.data?.finish_available !== false;
  const finishRunning = useRunningFinish(taskId);
  const canFinish = sessions.some((candidate) => candidate.state !== "finished");
  // The server answers 409 to a finish while a session is still starting.
  const starting = sessions.some((candidate) => candidate.state === "starting");
  const blockedReason = finishRunning ? FINISH_RUNNING : starting ? START_RUNNING : undefined;
  // Only pull requests tied to a session count (as in the server's finish
  // candidates): one recorded as a reference does not turn Finish into Merge
  // and finish.
  const hasPullRequest = (useTask(taskId).data?.pull_requests ?? []).some((pr) =>
    sessions.some(
      (candidate) =>
        pr.agent_id === candidate.id || (candidate.branch !== "" && pr.branch === candidate.branch),
    ),
  );
  const newestFirst = [...sessions].sort((a, b) => b.created_at.localeCompare(a.created_at));

  return (
    <div className={styles.toolbar} role="toolbar" aria-label="Agent session">
      {sessions.length > 1 && (
        <select
          className={styles.select}
          aria-label="Session"
          value={session.id}
          onChange={(event) => onSelect(event.target.value)}
        >
          {newestFirst.map((candidate) => (
            <option key={candidate.id} value={candidate.id}>
              {startedAt(candidate)} {candidate.branch}
            </option>
          ))}
        </select>
      )}
      <span
        className={styles.state}
        data-working={session.state === "running" && !session.attention ? "" : undefined}
      >
        {stateLabel(session.state, question, session.attention)}
      </span>
      {previewUrl !== null && previewUrl !== undefined && (
        <a className={styles.button} href={previewUrl} target="_blank" rel="noopener">
          Preview
        </a>
      )}
      {!finished && (
        <button
          type="button"
          className={styles.button}
          onClick={() => void copyText(session.worktree_path)}
        >
          Copy path
        </button>
      )}
      {!finished && canRun && <ChangesPopover changes={changes.data ?? []} />}
      <AgentJobs taskId={taskId} />
      <span className={styles.spacer} />
      {canFinish && canMerge && (
        <button
          type="button"
          className={styles.button}
          disabled={blockedReason !== undefined}
          // title, not aria-label: it becomes the accessible description and keeps
          // the accessible name "Merge" that the visible label promises.
          title={blockedReason ?? MERGE_HINT}
          onClick={() => setMerging(true)}
        >
          <ButtonIcon icon={GitMerge} />
          Merge
        </button>
      )}
      {canFinish && canMerge && (
        <button
          type="button"
          className={`${styles.button} ${styles.primary}`}
          disabled={blockedReason !== undefined}
          title={blockedReason}
          onClick={() => setFinishing(true)}
        >
          {hasPullRequest ? "Merge and finish" : "Finish"}
        </button>
      )}
      {merging && <MergeDialog taskId={taskId} onClose={() => setMerging(false)} />}
      {finishing && <FinishDialog taskId={taskId} onClose={() => setFinishing(false)} />}
    </div>
  );
}
