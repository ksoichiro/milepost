import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState, type JSX, type ReactNode } from "react";
import { useCancelAgentStart } from "../../api/mutations";
import { queryKeys, useAgentStatus, useSessionRunner } from "../../api/queries";
import type { AgentEvent, AgentSession } from "../../api/types";
import styles from "./Conversation.module.css";
import { ActivityBar } from "./ActivityBar";
import { Timeline } from "./ConversationTimeline";
import { slashCommands } from "./slashCommands";
import { MessageBox } from "./MessageBox";
import { PendingMessages } from "./PendingMessages";
import { ReplySuggestions } from "./ReplySuggestions";
import { ResumeCard } from "./ResumeCard";
import { buildTimeline, type TimelineItem } from "./timeline";
import { needsOlder } from "./needsOlder";
import { RunnerOfflineNotice, RunnerWaitNotice } from "../runners/RunnerWaitNotice";
import { rewindTarget } from "./rewindTarget";
import { SentProvider } from "./sentSignal";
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

// The list badges (task rows, chat rows) poll every 10 seconds. A resumed
// session can go from starting to idle within milliseconds, so the open
// session's state changes tell the owner of the list instead of waiting a poll.
function useStateChange(state: string, onStateChange: ((state: string) => void) | undefined) {
  const seen = useRef(state);
  useEffect(() => {
    if (seen.current === state) return;
    seen.current = state;
    onStateChange?.(state);
  }, [state, onStateChange]);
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

// One session's conversation: the stream, the timeline with its cards, the
// resume card, the activity bar and the message box. The toolbar is the
// caller's (a task session and a chat offer different actions); it gets the
// session as fresh as the stream has it.
export function Conversation({
  initial,
  toolbar,
  onStateChange,
}: {
  initial: AgentSession;
  toolbar: (live: AgentSession, question: boolean) => ReactNode;
  onStateChange?: (state: string) => void;
}): JSX.Element {
  const { events, session, loaded, failed, hasOlder, loadingOlder, olderFailed, loadOlder } =
    useAgentStream(initial.id);
  const live = session ?? initial;
  const state = live.state;
  const worktree = live.worktree_path;
  const { effort, permission_mode: permissionMode } = live;
  const items = useMemo(
    () => buildTimeline(events, state, worktree, { effort, permissionMode }),
    [events, state, worktree, effort, permissionMode],
  );
  useRefetchOnTurnEnd(initial.id, events);
  const commands = useMemo(() => slashCommands(events), [events]);
  // Counts the owner's own sends; the Timeline jumps to the bottom on each.
  const [sentCount, setSentCount] = useState(0);
  const notifySent = useCallback(() => setSentCount((n) => n + 1), []);
  useStateChange(state, onStateChange);
  const status = useAgentStatus().data;
  const unavailable = status?.available === false ? status.reason : undefined;
  const question = questionPending(items);
  const { wait } = useSessionRunner(live);
  const listsWaiting = wait !== undefined && state !== "starting";
  const cancelStart = useCancelAgentStart();
  // A pending card or the meter's inputs can lie beyond the first page (a busy
  // subagent fills it), and neither is scrolled to, so the Timeline's own
  // triggers never fetch them. Keyed on loadingOlder, this chains pages. A
  // failed page stops it (offline would retry forever) until the stream is
  // back or the user scrolls up.
  const missing = needsOlder(items, events, state);
  useEffect(() => {
    if (loaded && hasOlder && !loadingOlder && !olderFailed && missing) loadOlder();
  }, [loaded, hasOlder, loadingOlder, olderFailed, missing, loadOlder]);
  return (
    <SentProvider value={notifySent}>
      {toolbar(live, question)}
      <Timeline
        items={items}
        sessionState={state}
        sessionId={initial.id}
        editableKey={rewindTarget(items, state, live.backend)}
        chat={live.kind === "chat"}
        loaded={loaded}
        failed={failed}
        hasOlder={hasOlder}
        loadingOlder={loadingOlder}
        onNeedOlder={loadOlder}
        jumpSignal={sentCount}
      />
      {live.resume_at != null && <ResumeCard session={live} />}
      <div className={styles.dock}>
        {wait !== undefined &&
          (state === "starting" ? (
            <RunnerWaitNotice
              wait={wait}
              canceling={cancelStart.isPending}
              onCancel={() => cancelStart.mutate(initial.id)}
            />
          ) : (
            <RunnerOfflineNotice wait={wait} />
          ))}
        {listsWaiting && <PendingMessages sessionId={initial.id} runner={wait.runner} />}
        <ActivityBar session={live} question={question} events={events} held={wait !== undefined} />
        {unavailable === undefined && (
          <ReplySuggestions sessionId={initial.id} items={items} sessionState={state} />
        )}
        <MessageBox
          sessionId={initial.id}
          finished={state === "finished"}
          unavailable={unavailable}
          commands={commands}
          chat={live.kind === "chat"}
          listsWaiting={listsWaiting}
        />
      </div>
    </SentProvider>
  );
}
