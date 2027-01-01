import { Server } from "lucide-react";
import { useInterruptAgent, useRestartAgent } from "../../api/mutations";
import { useAgentStatus, useSessionRunner } from "../../api/queries";
import type { AgentEvent, AgentSession } from "../../api/types";
import { useOnline } from "../../lib/online";
import { LOCAL_RUNNER, runnerLabel } from "../runners/runnerText";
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
  held = false,
}: {
  session: AgentSession;
  question: boolean;
  events: AgentEvent[];
  // The session waits for its runner, which the notice above says.
  held?: boolean;
}) {
  const online = useOnline();
  const status = useAgentStatus();
  const { runner } = useSessionRunner(session);
  const interrupt = useInterruptAgent(session.id);
  const restart = useRestartAgent(session.id);
  const text = held ? null : barText(session.state, question);
  // Interrupt runs a command on the host, so it follows the toolbar's rule.
  const canRun = online && !held && status.data?.available !== false;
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
      {/* Only an idle session has a host and no turn to cut off. */}
      {session.state === "idle" && canRun && (
        <button
          type="button"
          className={styles.button}
          disabled={restart.isPending}
          title="Stop the agent and start it again with the same conversation, so changed MCP settings, CLAUDE.md, plugins and hooks are read"
          onClick={() => restart.mutate()}
        >
          Restart
        </button>
      )}
      {runner !== "" && (
        <span className={styles.runner} title={`Runs on ${runnerLabel(runner)}`}>
          <Server size={12} aria-hidden />
          {runnerLabel(runner)}
        </span>
      )}
      <UsageMeters
        events={events}
        backend={session.backend}
        runnerId={session.runner_id ?? LOCAL_RUNNER}
      />
    </div>
  );
}
