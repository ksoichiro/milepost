import { useEffect, useState } from "react";
import {
  useAgentChanges,
  useAgentSession,
  useAgentStatus,
  useRunningFinish,
  useTask,
  useTerminalsAvailable,
} from "../../api/queries";
import { useRefreshPullRequests } from "../../api/mutations";
import { PRStatusIcon } from "../pull-requests/PRStatusIcon";
import { prWords } from "../pull-requests/prStatus";
import type { AgentSession } from "../../api/types";
import { copyText } from "../../lib/clipboard";
import { sessionLink } from "../../lib/sessionLink";
import { useOnline } from "../../lib/online";
import { AgentJobs } from "./AgentJobs";
import { ChangesPopover } from "./ChangesPopover";
import { FinishDialog } from "./FinishDialog";
import { MergeDialog } from "./MergeDialog";
import { ReviewDialog } from "./ReviewDialog";
import { takeReviewRequest, useReviewRequested } from "./reviewRequest";
import { FINISH_RUNNING, START_RUNNING } from "./useAgentStart";
import { stateLabel } from "./stateLabel";
import { openTerminal } from "../terminal/terminalState";
import styles from "./AgentToolbar.module.css";
import { formatDateTime } from "../../lib/dateTime";
import { Select } from "../../components/Select";
import { ToolbarAction } from "../../components/ToolbarAction";
import {
  Check,
  Clipboard,
  Link as LinkIcon,
  ExternalLink,
  GitMerge,
  GitPullRequestArrow,
  SearchCheck,
  SquareTerminal,
} from "lucide-react";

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
  const terminals = useTerminalsAvailable();
  const [finishing, setFinishing] = useState(false);
  const [merging, setMerging] = useState(false);
  const [reviewing, setReviewing] = useState(false);
  const finished = session.state === "finished";
  // The session response carries preview_url; the tab refetches it when a
  // turn ends, so a preview the agent started shows up without a reload.
  const fetched = useAgentSession(session.id).data;
  const previewUrl = fetched?.preview_url ?? session.preview_url;
  const changes = useAgentChanges(session.id, !finished);
  // Actions that run commands are hidden offline and while the server
  // reports agent sessions unavailable.
  const canRun = online && status.data?.available !== false;
  const reviewRequested = useReviewRequested(taskId, session.id);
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
  const pullRequests = useTask(taskId, 5000).data?.pull_requests ?? [];
  const refreshPullRequests = useRefreshPullRequests().mutate;
  const hasPullRequests = pullRequests.length > 0;
  useEffect(() => {
    if (hasPullRequests && online) refreshPullRequests(taskId);
  }, [taskId, hasPullRequests, online, refreshPullRequests]);
  const hasPullRequest = pullRequests.some((pr) =>
    sessions.some(
      (candidate) =>
        pr.agent_id === candidate.id || (candidate.branch !== "" && pr.branch === candidate.branch),
    ),
  );
  const newestFirst = [...sessions].sort((a, b) => b.created_at.localeCompare(a.created_at));

  return (
    <div className={styles.toolbar} role="toolbar" aria-label="Agent session">
      {sessions.length > 1 && (
        <Select
          compact
          className={styles.select}
          aria-label="Session"
          value={session.id}
          onChange={onSelect}
          options={newestFirst.map((candidate) => ({
            value: candidate.id,
            label: `${startedAt(candidate)} ${candidate.branch}`,
          }))}
        />
      )}
      <span
        className={styles.state}
        data-working={session.state === "running" && !session.attention ? "" : undefined}
      >
        {stateLabel(session.state, question, session.attention)}
      </span>
      {previewUrl !== null && previewUrl !== undefined && (
        <ToolbarAction label="Preview">
          <a
            aria-label="Preview"
            className={styles.button}
            href={previewUrl}
            target="_blank"
            rel="noopener"
          >
            <ExternalLink size={14} aria-hidden />
          </a>
        </ToolbarAction>
      )}
      <ToolbarAction label="Copy link">
        <button
          type="button"
          aria-label="Copy link"
          className={styles.button}
          onClick={() =>
            void copyText(
              sessionLink(window.location, session.id, {
                prefix: taskId.split("-")[0],
                tab: "agent",
              }),
            )
          }
        >
          <LinkIcon size={14} aria-hidden />
        </button>
      </ToolbarAction>
      {!finished && (
        <ToolbarAction label="Copy path">
          <button
            type="button"
            aria-label="Copy path"
            className={styles.button}
            onClick={() => void copyText(session.worktree_path)}
          >
            <Clipboard size={14} aria-hidden />
          </button>
        </ToolbarAction>
      )}
      {!finished && terminals && (
        <ToolbarAction label="Terminal in this worktree">
          <button
            type="button"
            aria-label="Terminal"
            className={styles.button}
            onClick={() => openTerminal({ sessionId: session.id })}
          >
            <SquareTerminal size={14} aria-hidden />
          </button>
        </ToolbarAction>
      )}
      {!finished && canRun && <ChangesPopover changes={changes.data ?? []} />}
      {!finished && canRun && (
        <ToolbarAction label="Review">
          <button
            type="button"
            aria-label="Review"
            className={styles.button}
            onClick={() => setReviewing(true)}
          >
            <SearchCheck size={14} aria-hidden />
          </button>
        </ToolbarAction>
      )}
      <AgentJobs taskId={taskId} />
      {pullRequests.map((pr) => (
        <a
          key={pr.id}
          className={styles.button}
          aria-label={`Pull request #${pr.number}`}
          title={`${pr.url} ${prWords(pr, { glyphs: false })}`.trim()}
          href={pr.url}
          target="_blank"
          rel="noopener noreferrer"
        >
          <PRStatusIcon pr={pr} />#{pr.number}
        </a>
      ))}
      <span className={styles.spacer} />
      {canFinish && canMerge && (
        <ToolbarAction label={blockedReason ?? MERGE_HINT}>
          <button
            type="button"
            aria-label="Merge"
            title={blockedReason ?? MERGE_HINT}
            className={styles.button}
            disabled={blockedReason !== undefined}
            onClick={() => setMerging(true)}
          >
            <GitMerge size={14} aria-hidden />
          </button>
        </ToolbarAction>
      )}
      {canFinish && canMerge && (
        <ToolbarAction label={blockedReason ?? (hasPullRequest ? "Merge and finish" : "Finish")}>
          <button
            type="button"
            aria-label={hasPullRequest ? "Merge and finish" : "Finish"}
            title={blockedReason}
            className={`${styles.button} ${styles.primary}`}
            disabled={blockedReason !== undefined}
            onClick={() => setFinishing(true)}
          >
            {hasPullRequest ? (
              <GitPullRequestArrow size={14} aria-hidden />
            ) : (
              <Check size={14} aria-hidden />
            )}
          </button>
        </ToolbarAction>
      )}
      {merging && <MergeDialog taskId={taskId} onClose={() => setMerging(false)} />}
      {finishing && (
        <FinishDialog taskId={taskId} sessions={sessions} onClose={() => setFinishing(false)} />
      )}
      {(reviewing || (reviewRequested && !finished && canRun)) && (
        <ReviewDialog
          taskId={taskId}
          sessionId={session.id}
          onClose={() => {
            setReviewing(false);
            takeReviewRequest();
          }}
        />
      )}
    </div>
  );
}
