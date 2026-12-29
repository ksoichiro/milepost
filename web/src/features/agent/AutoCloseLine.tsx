import { useAutoClose } from "../../api/queries";
import type { AgentSession } from "../../api/types";
import styles from "./AutoCloseLine.module.css";

const AT_REST: ReadonlySet<string> = new Set(["idle", "stopped", "failed", "finished"]);

// Says why a finished-looking task stays open in a project that closes finished
// tasks. Hidden while a session works: "a session is running" tells nothing.
export function AutoCloseLine({
  taskId,
  sessions,
}: {
  taskId: string;
  sessions: ReadonlyArray<Pick<AgentSession, "state">>;
}) {
  const atRest = sessions.length > 0 && sessions.every((session) => AT_REST.has(session.state));
  const result = useAutoClose(taskId, atRest).data;
  const reasons = result?.reasons ?? [];
  if (!atRest || result?.enabled !== true || reasons.length === 0) return null;
  // The reasons are also written for a comment, so names come in backticks.
  const parts = reasons.join("; ").split(/`([^`]+)`/);
  return (
    <p className={styles.line}>
      Not closed automatically:{" "}
      {parts.map((part, index) => (index % 2 === 1 ? <code key={index}>{part}</code> : part))}
    </p>
  );
}
