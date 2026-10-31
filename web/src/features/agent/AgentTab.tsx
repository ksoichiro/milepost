import { useMemo } from "react";
import { useTask } from "../../api/queries";
import type { AgentSession } from "../../api/types";
import styles from "./AgentTab.module.css";
import { Timeline } from "./ConversationTimeline";
import { buildTimeline } from "./timeline";
import { useAgentStream } from "./useAgentStream";

function Conversation({ initial }: { initial: AgentSession }) {
  const { events, session } = useAgentStream(initial.id);
  const state = session?.state ?? initial.state;
  const worktree = session?.worktree_path ?? initial.worktree_path;
  const items = useMemo(() => buildTimeline(events, state, worktree), [events, state, worktree]);
  return <Timeline items={items} sessionState={state} />;
}

export function AgentTab({ taskId }: { taskId: string }) {
  const task = useTask(taskId).data;
  // Task 13 adds a select; until then the newest session is shown.
  const newest = [...(task?.agent_sessions ?? [])].sort((a, b) =>
    b.created_at.localeCompare(a.created_at),
  )[0];
  return (
    <section className={styles.tab} aria-label="Agent" data-task-id={taskId}>
      {newest === undefined ? (
        <p className={styles.message}>No agent session yet.</p>
      ) : (
        <Conversation key={newest.id} initial={newest} />
      )}
    </section>
  );
}
