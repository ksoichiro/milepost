import { useWithdrawAgentMessage } from "../../api/mutations";
import { useAgentMessages } from "../../api/queries";
import styles from "./PendingMessages.module.css";

// Messages the agent has not taken yet while its runner is offline. They are
// delivered in this order once the agent can be reached.
export function PendingMessages({ sessionId, runner }: { sessionId: string; runner: string }) {
  const messages = useAgentMessages(sessionId, true).data ?? [];
  const withdraw = useWithdrawAgentMessage(sessionId);
  if (messages.length === 0) return null;
  return (
    <section className={styles.pending} aria-label="Messages waiting for delivery">
      <span className={styles.heading}>Waiting for the agent on {runner}</span>
      <ul className={styles.list}>
        {messages.map((message) => {
          const images = message.image_ids?.length ?? 0;
          const text =
            message.text !== "" ? message.text : images === 1 ? "1 image" : `${images} images`;
          return (
            <li key={message.id} className={styles.item}>
              <span className={styles.text}>{text}</span>
              <button
                type="button"
                className={styles.button}
                aria-label={`Withdraw ${text}`}
                disabled={withdraw.isPending}
                onClick={() => withdraw.mutate(message.id)}
              >
                Withdraw
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
