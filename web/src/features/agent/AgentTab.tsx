import styles from "./AgentTab.module.css";

// Placeholder until the conversation view arrives.
export function AgentTab({ taskId }: { taskId: string }) {
  return (
    <section className={styles.tab} aria-label="Agent" data-task-id={taskId}>
      <p className={styles.message}>Agent session</p>
    </section>
  );
}
