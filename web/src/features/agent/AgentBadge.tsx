import styles from "./AgentBadge.module.css";

const labels: Record<string, string> = {
  working: "Working",
  needs_you: "Needs you",
  your_turn: "Your turn",
  failed: "Failed",
};

// An unknown state (a newer server) shows nothing rather than a raw token.
export function AgentBadge({ state }: { state: string | null }) {
  const label = state === null ? undefined : labels[state];
  if (state === null || label === undefined) return null;
  return (
    <span className={styles.badge} data-state={state} title={`Agent: ${label}`}>
      {label}
    </span>
  );
}
