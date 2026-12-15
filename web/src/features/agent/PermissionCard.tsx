import { useState } from "react";
import { Check, X } from "lucide-react";
import { ApiError } from "../../api/client";
import { useAnswerAgent } from "../../api/mutations";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Markdown } from "../task-detail/Markdown";
import { lineDiff } from "./lineDiff";
import styles from "./PromptCard.module.css";
import { useNotifySent } from "./sentSignal";
import type { TimelineItem } from "./timeline";

type Card = Extract<TimelineItem, { kind: "card" }>;

function fields(input: unknown): Record<string, unknown> {
  return typeof input === "object" && input !== null && !Array.isArray(input)
    ? (input as Record<string, unknown>)
    : {};
}

function str(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function ToolInput({ toolName, input }: { toolName: string; input: unknown }) {
  const f = fields(input);
  if (toolName === "Bash" && typeof f.command === "string") {
    return <pre className={styles.pre}>{f.command}</pre>;
  }
  if (toolName === "Edit" && typeof f.file_path === "string") {
    const diff = lineDiff(str(f.old_string), str(f.new_string));
    return (
      <>
        <div className={styles.path}>{f.file_path}</div>
        <pre className={styles.pre} aria-label="Diff">
          {diff.map((line, i) => (
            <div
              key={i}
              className={line.sign === "+" ? styles.added : line.sign === "-" ? styles.removed : ""}
            >
              {line.sign}
              {line.text}
            </div>
          ))}
        </pre>
      </>
    );
  }
  if (toolName === "Write" && typeof f.file_path === "string" && typeof f.content === "string") {
    return (
      <>
        <div className={styles.path}>{f.file_path}</div>
        <pre className={styles.pre} aria-label="Content">
          {f.content}
        </pre>
      </>
    );
  }
  if (toolName === "ExitPlanMode" && typeof f.plan === "string") {
    return <Markdown>{f.plan}</Markdown>;
  }
  return <pre className={styles.pre}>{JSON.stringify(input, null, 2)}</pre>;
}

const DEFAULT_DENY_MESSAGE = "The user denied this request.";

export function PermissionCard({ sessionId, item }: { sessionId: string; item: Card }) {
  const answer = useAnswerAgent(sessionId);
  const notifySent = useNotifySent();
  const [message, setMessage] = useState("");
  const conflict = answer.error instanceof ApiError && answer.error.status === 409;
  // After success the card stays until the stream marks it answered, so keep it disabled
  // to avoid a second send that would come back as a 409.
  const busy = answer.isPending || answer.isSuccess;

  return (
    <div className={styles.card} data-testid="permission-card">
      <div className={styles.title}>{item.toolName}</div>
      <ToolInput toolName={item.toolName} input={item.input} />
      <input
        className={styles.input}
        aria-label="Reason for denying"
        placeholder="Reason for denying (optional)"
        value={message}
        onChange={(event) => setMessage(event.target.value)}
      />
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          disabled={busy}
          onClick={() =>
            answer.mutate(
              {
                request_id: item.requestId,
                behavior: "allow",
                updated_input: item.input,
              },
              { onSuccess: notifySent },
            )
          }
        >
          <ButtonIcon icon={Check} />
          Allow
        </button>
        <button
          type="button"
          className={styles.button}
          disabled={busy}
          onClick={() =>
            answer.mutate(
              {
                request_id: item.requestId,
                behavior: "deny",
                // An empty message reaches the agent as a refusal with no words.
                message: message.trim() === "" ? DEFAULT_DENY_MESSAGE : message,
              },
              { onSuccess: notifySent },
            )
          }
        >
          <ButtonIcon icon={X} />
          Deny
        </button>
        {conflict && <span className={styles.conflict}>Already answered</span>}
      </div>
    </div>
  );
}
