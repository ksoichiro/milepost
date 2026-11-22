import { CircleAlert, CircleX, Loader, MessageCircle } from "lucide-react";
import styles from "./AgentBadge.module.css";

const states = {
  working: { label: "Working", Icon: Loader },
  needs_you: { label: "Needs you", Icon: CircleAlert },
  your_turn: { label: "Your turn", Icon: MessageCircle },
  failed: { label: "Failed", Icon: CircleX },
} as const;

// An unknown state (a newer server) shows nothing rather than a raw token.
export function AgentBadge({
  state,
  variant = "full",
}: {
  state: string | null;
  variant?: "icon" | "full";
}) {
  const entry = state === null ? undefined : states[state as keyof typeof states];
  if (!entry) return null;
  const { label, Icon } = entry;
  return (
    <span
      className={`${styles.badge} ${variant === "icon" ? styles.icon : ""}`}
      data-state={state}
      title={`Agent: ${label}`}
      role={variant === "icon" ? "img" : undefined}
      aria-label={variant === "icon" ? label : undefined}
    >
      <Icon size={14} aria-hidden="true" />
      {variant === "full" && label}
    </span>
  );
}
