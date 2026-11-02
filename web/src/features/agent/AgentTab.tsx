import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { queryKeys, useAgentStatus, useTask } from "../../api/queries";
import type { AgentEvent, AgentSession } from "../../api/types";
import styles from "./AgentTab.module.css";
import { ActivityBar } from "./ActivityBar";
import { AgentJobs } from "./AgentJobs";
import { AgentToolbar } from "./AgentToolbar";
import { FinishFailedBanner } from "./FinishFailedBanner";
import { Timeline } from "./ConversationTimeline";
import { MessageBox } from "./MessageBox";
import { ResumeCard } from "./ResumeCard";
import { buildTimeline, type TimelineItem } from "./timeline";
import { needsOlder } from "./needsOlder";
import { useAgentStream } from "./useAgentStream";

// A turn ends with a result event. The files changed, the preview URL and the
// plan usage may have moved by then, so they are fetched again (spec 4.12 and 4.13).
function useRefetchOnTurnEnd(sessionId: string, events: AgentEvent[]) {
  const qc = useQueryClient();
  const lastResult = events.findLast(
    (event) => event.type === "result" || event.type.startsWith("result/"),
  )?.seq;
  const seen = useRef(lastResult);
  useEffect(() => {
    // The first value is history; the queries are fetching it already.
    if (seen.current === lastResult) return;
    seen.current = lastResult;
    void qc.invalidateQueries({ queryKey: queryKeys.agentChanges(sessionId) });
    void qc.invalidateQueries({ queryKey: queryKeys.agentSession(sessionId) });
    void qc.invalidateQueries({ queryKey: queryKeys.agentRateLimit });
  }, [qc, sessionId, lastResult]);
}

// The list badge comes from the task list, which polls every 10 seconds. A
// resumed session can go from starting to idle within milliseconds, so the
// open session's state changes refresh the list instead of waiting a poll.
function useRefreshTasksOnStateChange(taskId: string, state: string) {
  const qc = useQueryClient();
  const seen = useRef(state);
  useEffect(() => {
    if (seen.current === state) return;
    seen.current = state;
    void qc.invalidateQueries({ queryKey: ["tasks"] });
    void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
  }, [qc, taskId, state]);
}

// Whether a pending card is an AskUserQuestion; cards of subagents sit under
// their tool call.
function questionPending(items: TimelineItem[]): boolean {
  return items.some(
    (item) =>
      (item.kind === "card" && item.pending && item.toolName === "AskUserQuestion") ||
      (item.kind === "tool" && questionPending(item.children)),
  );
}

function Conversation({
  taskId,
  initial,
  sessions,
  onSelect,
}: {
  taskId: string;
  initial: AgentSession;
  sessions: AgentSession[];
  onSelect(id: string): void;
}) {
  const { events, session, loaded, hasOlder, loadingOlder, loadOlder } = useAgentStream(initial.id);
  const live = session ?? initial;
  const state = live.state;
  const worktree = live.worktree_path;
  const items = useMemo(() => buildTimeline(events, state, worktree), [events, state, worktree]);
  useRefetchOnTurnEnd(initial.id, events);
  useRefreshTasksOnStateChange(taskId, state);
  const status = useAgentStatus().data;
  const unavailable = status?.available === false ? status.reason : undefined;
  const question = questionPending(items);
  // A pending card or the meter's inputs can lie beyond the first page (a busy
  // subagent fills it), and neither is scrolled to, so the Timeline's own
  // triggers never fetch them. Keyed on loadingOlder, this chains pages.
  const missing = needsOlder(items, events, state);
  useEffect(() => {
    if (loaded && hasOlder && !loadingOlder && missing) loadOlder();
  }, [loaded, hasOlder, loadingOlder, missing, loadOlder]);
  return (
    <>
      <AgentToolbar
        taskId={taskId}
        sessions={sessions}
        session={live}
        question={question}
        onSelect={onSelect}
      />
      <Timeline
        items={items}
        sessionState={state}
        sessionId={initial.id}
        loaded={loaded}
        hasOlder={hasOlder}
        loadingOlder={loadingOlder}
        onNeedOlder={loadOlder}
      />
      {live.resume_at != null && <ResumeCard session={live} />}
      <ActivityBar session={live} question={question} events={events} />
      <MessageBox
        sessionId={initial.id}
        finished={state === "finished"}
        unavailable={unavailable}
      />
    </>
  );
}

// `requested` is the session ID from the URL (a link from the pull request
// list, or a fresh start). The select overrides it until the URL asks again.
export function AgentTab({ taskId, requested }: { taskId: string; requested?: string }) {
  const task = useTask(taskId).data;
  const sessions = task?.agent_sessions ?? [];
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const [seenRequest, setSeenRequest] = useState(requested);
  if (seenRequest !== requested) {
    setSeenRequest(requested);
    setPicked(undefined);
  }
  const newest = [...sessions].sort((a, b) => b.created_at.localeCompare(a.created_at))[0];
  // A requested session that is not in the task yet (the task is still being
  // refetched after a start) falls back to the newest.
  const shown = sessions.find((candidate) => candidate.id === (picked ?? requested)) ?? newest;
  return (
    <section className={styles.tab} aria-label="Agent" data-task-id={taskId}>
      <FinishFailedBanner taskId={taskId} sessions={sessions} />
      {shown === undefined ? (
        <p className={styles.message}>No agent session yet.</p>
      ) : (
        <Conversation
          key={shown.id}
          taskId={taskId}
          initial={shown}
          sessions={sessions}
          onSelect={setPicked}
        />
      )}
      <AgentJobs taskId={taskId} />
    </section>
  );
}
