import { useInterruptAgent } from "../../api/mutations";
import { useAgentStatus } from "../../api/queries";
import type { AgentSession } from "../../api/types";
import { useOnline } from "../../lib/online";
import styles from "./ActivityBar.module.css";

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
// while the agent works: the state and the way to stop it (spec 4.8).
export function ActivityBar({ session, question }: { session: AgentSession; question: boolean }) {
  const online = useOnline();
  const status = useAgentStatus();
  const interrupt = useInterruptAgent(session.id);
  const text = barText(session.state, question);
  if (text === null) return null;
  // Interrupt runs a command on the host, so it follows the toolbar's rule.
  const canRun = online && status.data?.available !== false;
  const working = session.state === "running" || session.state === "requires_action";
  return (
    <div className={styles.bar} role="status" aria-label="Agent activity">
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
    </div>
  );
}
