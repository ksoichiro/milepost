import { useInterruptAgent } from "../../api/mutations";
import { useAgentStatus } from "../../api/queries";
import type { AgentEvent, AgentSession } from "../../api/types";
import { useOnline } from "../../lib/online";
import styles from "./ActivityBar.module.css";
import { UsageMeters } from "./UsageMeters";

function barText(state: AgentSession["state"], question: boolean): string | null {
  switch (state) {
    case "starting":
      return "Starting…";
    case "running":
      return "Working…";
    case "requires_action":
      return question ? "Waiting for your answer" : "Waiting for your approval";
    default:
      return null;
  }
}

// Sits directly above the input box because that is where the owner looks
// while the agent works: the state and the way to stop it (spec 4.8). The
// usage meters stay on the right in every state, so the bar is always shown.
export function ActivityBar({
  session,
  question,
  events,
}: {
  session: AgentSession;
  question: boolean;
  events: AgentEvent[];
}) {
  const online = useOnline();
  const status = useAgentStatus();
  const interrupt = useInterruptAgent(session.id);
  const text = barText(session.state, question);
  // Interrupt runs a command on the host, so it follows the toolbar's rule.
  const canRun = online && status.data?.available !== false;
  const working = session.state === "running" || session.state === "requires_action";
  return (
    <div className={styles.bar} role="status" aria-label="Agent activity">
      {text !== null && (
        <>
          <span className={styles.spinner} aria-hidden />
          <span className={styles.text}>{text}</span>
          {working && canRun && (
            <button
              type="button"
              className={styles.button}
              disabled={interrupt.isPending}
              onClick={() => interrupt.mutate()}
            >
              Interrupt
            </button>
          )}
        </>
      )}
      <UsageMeters events={events} />
    </div>
  );
}
