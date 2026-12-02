import { useState, type JSX } from "react";
import { useSendAgentMessage } from "../../api/mutations";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./ReplySuggestions.module.css";
import {
  extractSuggestions,
  replyText,
  suggestionSource,
  type SuggestionTopic,
} from "./suggestions";
import type { TimelineItem } from "./timeline";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Send } from "lucide-react";
import { useNotifySent } from "./sentSignal";

// Buttons for the numbered options in the agent's last message, so a choice
// is one tap instead of typing "2" on a phone.
export function ReplySuggestions({
  sessionId,
  items,
  sessionState,
}: {
  sessionId: string;
  items: TimelineItem[];
  sessionState: string;
}): JSX.Element | null {
  const source = suggestionSource(items, sessionState);
  const topics = source === undefined ? [] : extractSuggestions(source.text);
  if (source === undefined || topics.length === 0) return null;
  // Keyed on the turn so the choices, the sent mark and a failed send's error
  // all start over when the agent answers again.
  return <Strip key={source.resultSeq} sessionId={sessionId} topics={topics} />;
}

function Strip({
  sessionId,
  topics,
}: {
  sessionId: string;
  topics: SuggestionTopic[];
}): JSX.Element {
  const send = useSendAgentMessage(sessionId);
  const online = useOnline();
  const notifySent = useNotifySent();
  const [picks, setPicks] = useState<(number | undefined)[]>([]);
  // The old result stays the newest event until the owner's message arrives
  // on the stream, so after a successful send the buttons must stay off.
  const [sent, setSent] = useState(false);
  const disabled = !online || send.isPending || sent;
  const single = topics.length === 1;

  function submit(next: (number | undefined)[]) {
    if (!isOnline() || send.isPending || sent) return;
    send
      .mutateAsync({ text: replyText(topics, next), imageIds: [] })
      .then(() => {
        setSent(true);
        notifySent();
      })
      .catch(() => {
        // The failure is shown below from send.error; the choices stay.
      });
  }

  function pick(topic: number, number: number) {
    const next = [...picks];
    next[topic] = single ? number : next[topic] === number ? undefined : number;
    if (single) {
      submit(next);
      return;
    }
    setPicks(next);
  }

  const complete = topics.every((_, i) => picks[i] !== undefined);

  return (
    <div className={styles.strip} role="group" aria-label="Reply options">
      {topics.map((topic, i) => (
        <fieldset
          key={i}
          className={styles.topic}
          aria-label={topic.heading === undefined || single ? "Options" : undefined}
        >
          {topic.heading !== undefined && !single && (
            <legend className={styles.heading}>{topic.heading}</legend>
          )}
          <div className={styles.options}>
            {topic.options.map((option) => (
              <button
                key={option.number}
                type="button"
                className={styles.option}
                aria-pressed={single ? undefined : picks[i] === option.number}
                disabled={disabled}
                title={online ? undefined : "offline"}
                onClick={() => pick(i, option.number)}
              >
                {`${option.number}. ${option.label}`}
              </button>
            ))}
          </div>
        </fieldset>
      ))}
      {!single && (
        <button
          type="button"
          className={styles.send}
          disabled={!complete || disabled}
          title={online ? undefined : "offline"}
          onClick={() => submit(picks)}
        >
          <ButtonIcon icon={Send} />
          Send
        </button>
      )}
      {send.isError && (
        <p className={styles.error} role="alert">
          {send.error.message}
        </p>
      )}
    </div>
  );
}
